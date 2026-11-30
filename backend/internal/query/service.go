package query

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/pg"
)

type service struct{ db *pg.DB }

// New returns the read model over the pool. It never opens a transaction.
func New(db *pg.DB) Service { return &service{db: db} }

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// ---- Runs -----------------------------------------------------------------

// runSelect is the Run DTO from one runs row plus its environment and
// counts. Used by Runs, Run and IdentityRuns with different WHERE clauses.
const runSelect = `
	SELECT r.id, coalesce(r.branch, ''), coalesce(r.commit_sha, ''), r.status, coalesce(e.key, ''), r.started_at, r.finished_at,
	       (SELECT count(*) FROM test_results t WHERE t.run_id = r.id),
	       (SELECT count(*) FROM test_results t WHERE t.run_id = r.id AND t.final_status = 'passed'),
	       (SELECT count(*) FROM test_results t WHERE t.run_id = r.id AND t.final_status IN ('failed', 'timed_out', 'interrupted')),
	       (SELECT count(*) FROM test_results t WHERE t.run_id = r.id AND t.final_status = 'flaky_pass')
	  FROM runs r LEFT JOIN environments e ON e.id = r.environment_id`

func scanRun(row interface{ Scan(dest ...any) error }) (Run, error) {
	var r Run
	var finished *time.Time
	if err := row.Scan(&r.ID, &r.Branch, &r.CommitSHA, &r.Status, &r.EnvironmentName, &r.StartedAt, &finished,
		&r.TotalCount, &r.PassedCount, &r.FailedCount, &r.FlakyCount); err != nil {
		return Run{}, err
	}
	r.StartedAt = r.StartedAt.UTC()
	r.FinishedAt = utc(finished)
	if finished != nil {
		ms := finished.Sub(r.StartedAt).Milliseconds()
		if ms < 0 {
			ms = 0
		}
		r.DurationMs = &ms
	}
	return r, nil
}

var validRunStatus = map[string]bool{"queued": true, "running": true, "passed": true, "failed": true, "error": true, "cancelled": true}

// Runs — sort startedAt DESC, id DESC; keyset cursor on (started_at, id);
// index runs_environment_started for the environment case, otherwise the
// project's runs in time order.
func (s *service) Runs(ctx context.Context, projectID string, f RunFilter) (Page[Run], error) {
	if !isUUID(projectID) {
		return Page[Run]{}, ErrNotFound
	}
	if len(f.Q) > 200 {
		return Page[Run]{}, fmt.Errorf("%w: q longer than 200 characters", ErrInvalid)
	}
	if f.Status != "" && !validRunStatus[f.Status] {
		return Page[Run]{}, fmt.Errorf("%w: status %q", ErrInvalid, f.Status)
	}
	if f.Source != "" && f.Source != "playwright" && f.Source != "junit" && f.Source != "auto" {
		return Page[Run]{}, fmt.Errorf("%w: source %q", ErrInvalid, f.Source)
	}
	limit := clamp(f.Limit, 20)
	fh := filterHash("runs", f.Q, f.Status, f.Environment, f.Source, "-startedAt")
	var afterTime *time.Time
	var afterID *string
	if f.Cursor != "" {
		c, err := decodeCursor(f.Cursor, "runs", projectID, fh)
		if err != nil {
			return Page[Run]{}, err
		}
		t, err := time.Parse(time.RFC3339Nano, c.Time)
		if err != nil {
			return Page[Run]{}, ErrBadCursor
		}
		afterTime, afterID = &t, &c.ID
	}
	var q *string
	if f.Q != "" {
		like := "%" + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(f.Q, `\`, `\\`), "%", `\%`), "_", `\_`) + "%"
		q = &like
	}
	rows, err := s.db.Q(ctx).Query(ctx, runSelect+`
		 WHERE r.project_id = $1 AND r.deleted_at IS NULL
		   AND ($2::text IS NULL OR r.status = $2)
		   AND ($3::text IS NULL OR e.key = $3)
		   AND ($4::text IS NULL OR r.branch ILIKE $4 OR r.commit_sha ILIKE $4 OR r.local_run_id::text ILIKE $4)
		   AND ($5::text IS NULL OR CASE
		     WHEN r.trigger->>'source' = 'junit-import' AND r.trigger->>'importedBy' LIKE 'autotest:%' THEN 'auto'
		     WHEN r.trigger->>'source' = 'junit-import' THEN 'junit'
		     WHEN r.framework->>'name' = 'playwright' THEN 'playwright'
		     ELSE 'other' END = $5)
		   AND ($6::timestamptz IS NULL OR (r.started_at, r.id) < ($6, $7::uuid))
		 ORDER BY r.started_at DESC, r.id DESC
		 LIMIT $8`, projectID, nullable(f.Status), nullable(f.Environment), q, nullable(f.Source), afterTime, afterID, limit+1)
	if err != nil {
		return Page[Run]{}, err
	}
	defer rows.Close()
	var items []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return Page[Run]{}, err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return Page[Run]{}, err
	}
	page := Page[Run]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursor{Kind: "runs", Project: projectID, Filter: fh, Time: last.StartedAt.Format(time.RFC3339Nano), ID: last.ID})
	}
	if page.Items == nil {
		page.Items = []Run{}
	}
	return page, nil
}

func (s *service) Run(ctx context.Context, projectID, runID string) (Run, error) {
	if !isUUID(projectID) || !isUUID(runID) {
		return Run{}, ErrNotFound
	}
	r, err := scanRun(s.db.Q(ctx).QueryRow(ctx, runSelect+` WHERE r.project_id = $1 AND r.id = $2 AND r.deleted_at IS NULL`, projectID, runID))
	return r, mapErr(err)
}

// ---- Results --------------------------------------------------------------

// Results — failures first, then suite and name, id as tie-breaker; keyset
// on (rank, display_name, id).
func (s *service) Results(ctx context.Context, projectID, runID string, limit int, cur string) (Page[Result], error) {
	if !isUUID(projectID) || !isUUID(runID) {
		return Page[Result]{}, ErrNotFound
	}
	limit = clamp(limit, 50)
	fh := filterHash("results", runID)
	var afterRank *int
	var afterName, afterID *string
	if cur != "" {
		c, err := decodeCursor(cur, "results", projectID, fh)
		if err != nil {
			return Page[Result]{}, err
		}
		afterRank, afterName, afterID = &c.Rank, &c.Str, &c.ID
	}
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT t.id, t.display_name, coalesce(t.identity_raw->>'filePath', ''), t.final_status, t.attempt_count, t.duration_ms, t.stable_test_id,
		       coalesce(t.failure_category, ''), t.failure_observed_at,
		       CASE WHEN t.final_status IN ('failed', 'timed_out', 'interrupted') THEN 0 ELSE 1 END AS rank
		  FROM test_results t JOIN runs r ON r.id = t.run_id
		 WHERE r.project_id = $1 AND r.id = $2 AND r.deleted_at IS NULL
		   AND ($3::int IS NULL OR (CASE WHEN t.final_status IN ('failed', 'timed_out', 'interrupted') THEN 0 ELSE 1 END, t.display_name, t.id) > ($3, $4::text, $5::uuid))
		 ORDER BY rank, t.display_name, t.id
		 LIMIT $6`, projectID, runID, afterRank, afterName, afterID, limit+1)
	if err != nil {
		return Page[Result]{}, err
	}
	defer rows.Close()
	var items []Result
	var lastRank int
	for rows.Next() {
		var r Result
		var observed *time.Time
		if err := rows.Scan(&r.ID, &r.DisplayName, &r.FilePath, &r.FinalStatus, &r.AttemptCount, &r.DurationMs, &r.StableTestID, &r.FailureCategory, &observed, &lastRank); err != nil {
			return Page[Result]{}, err
		}
		r.FailureObservedAt = utc(observed)
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return Page[Result]{}, err
	}
	if len(items) == 0 {
		// An empty page is only an answer when the run is this project's; a
		// foreign or unknown run is 404, never "no results" (§11.3.3).
		var one int
		if err := s.db.Q(ctx).QueryRow(ctx, `SELECT 1 FROM runs WHERE project_id = $1 AND id = $2 AND deleted_at IS NULL`, projectID, runID).Scan(&one); err != nil {
			if errors.Is(err, pg.ErrNoRows) {
				return Page[Result]{}, ErrNotFound
			}
			return Page[Result]{}, err
		}
	}
	page := Page[Result]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[limit-1]
		rank := 1
		if last.FinalStatus == "failed" || last.FinalStatus == "timed_out" || last.FinalStatus == "interrupted" {
			rank = 0
		}
		page.NextCursor = encodeCursor(cursor{Kind: "results", Project: projectID, Filter: fh, Rank: rank, Str: last.DisplayName, ID: last.ID})
	}
	if page.Items == nil {
		page.Items = []Result{}
	}
	return page, nil
}

func (s *service) ResultDetail(ctx context.Context, projectID, resultID string) (ResultDetail, error) {
	if !isUUID(projectID) || !isUUID(resultID) {
		return ResultDetail{}, ErrNotFound
	}
	var d ResultDetail
	var observed *time.Time
	err := s.db.Q(ctx).QueryRow(ctx, `
		SELECT t.id, t.run_id, t.display_name, coalesce(t.identity_raw->>'filePath', ''), t.final_status, t.attempt_count, t.duration_ms, t.stable_test_id,
		       coalesce(t.failure_category, ''), t.failure_observed_at
		  FROM test_results t JOIN runs r ON r.id = t.run_id
		 WHERE r.project_id = $1 AND t.id = $2 AND r.deleted_at IS NULL`, projectID, resultID,
	).Scan(&d.Result.ID, &d.RunID, &d.Result.DisplayName, &d.Result.FilePath, &d.Result.FinalStatus, &d.Result.AttemptCount, &d.Result.DurationMs, &d.Result.StableTestID,
		&d.Result.FailureCategory, &observed)
	if err != nil {
		return ResultDetail{}, mapErr(err)
	}
	d.Result.FailureObservedAt = utc(observed)

	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT id, attempt, status, duration_ms, error->>'message', error->>'stack'
		  FROM test_result_attempts WHERE test_result_id = $1 ORDER BY attempt LIMIT 20`, resultID)
	if err != nil {
		return ResultDetail{}, err
	}
	d.Attempts = []Attempt{}
	attemptIDs := []string{}
	for rows.Next() {
		var a Attempt
		var id string
		var msg, stack *string
		if err := rows.Scan(&id, &a.Attempt, &a.Status, &a.DurationMs, &msg, &stack); err != nil {
			rows.Close()
			return ResultDetail{}, err
		}
		if msg != nil || stack != nil {
			a.Error = &AttemptError{Message: msg, Stack: stack}
		}
		a.Artifacts = []ArtifactRef{}
		d.Attempts = append(d.Attempts, a)
		attemptIDs = append(attemptIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ResultDetail{}, err
	}
	// Verified artifacts of those attempts, in one query; the project
	// condition is on the artifact row too (§11.3.3), not inherited.
	arts, err := s.db.Q(ctx).Query(ctx, `
		SELECT test_result_attempt_id, id, name, kind, content_type, coalesce(actual_bytes, declared_bytes), expires_at
		  FROM artifacts
		 WHERE project_id = $1 AND test_result_attempt_id = ANY($2::uuid[]) AND status = 'verified'
		 ORDER BY created_at, id`, projectID, attemptIDs)
	if err != nil {
		return ResultDetail{}, err
	}
	defer arts.Close()
	index := map[string]int{}
	for i, id := range attemptIDs {
		index[id] = i
	}
	for arts.Next() {
		var attemptID string
		var ref ArtifactRef
		if err := arts.Scan(&attemptID, &ref.ID, &ref.Name, &ref.Kind, &ref.ContentType, &ref.SizeBytes, &ref.ExpiresAt); err != nil {
			return ResultDetail{}, err
		}
		ref.ExpiresAt = ref.ExpiresAt.UTC()
		if i, ok := index[attemptID]; ok && len(d.Attempts[i].Artifacts) < 20 {
			d.Attempts[i].Artifacts = append(d.Attempts[i].Artifacts, ref)
		}
	}
	if err := arts.Err(); err != nil {
		return ResultDetail{}, err
	}

	// actorName: the user's email for USER events, the actor type otherwise.
	rows, err = s.db.Q(ctx).Query(ctx, `
		SELECT e.id, e.type, CASE e.actor_type WHEN 'USER' THEN coalesce(u.email, 'user') WHEN 'AI' THEN 'ai' ELSE 'system' END, e.occurred_at
		  FROM triage_events e
		  LEFT JOIN users u ON e.actor_type = 'USER' AND e.actor_id ~ '^[0-9a-f-]{36}$' AND u.id::text = e.actor_id
		 WHERE e.test_result_id = $1 AND e.project_id = $2
		 ORDER BY e.occurred_at, e.created_at LIMIT 100`, resultID, projectID)
	if err != nil {
		return ResultDetail{}, err
	}
	defer rows.Close()
	d.Events = []TriageEvent{}
	for rows.Next() {
		var ev TriageEvent
		if err := rows.Scan(&ev.ID, &ev.Type, &ev.ActorName, &ev.OccurredAt); err != nil {
			return ResultDetail{}, err
		}
		ev.OccurredAt = ev.OccurredAt.UTC()
		d.Events = append(d.Events, ev)
	}
	return d, rows.Err()
}

func (s *service) InvestigationEvidence(ctx context.Context, projectID, resultID string) (json.RawMessage, string, string, error) {
	d, err := s.ResultDetail(ctx, projectID, resultID)
	if err != nil {
		return nil, "", "", err
	}
	var run struct {
		Branch, CommitSHA, Environment string
	}
	if err := s.db.Q(ctx).QueryRow(ctx, `SELECT coalesce(r.branch, ''), coalesce(r.commit_sha, ''), coalesce(e.key, '') FROM runs r LEFT JOIN environments e ON e.id = r.environment_id
		WHERE r.project_id = $1 AND r.id = $2 AND r.deleted_at IS NULL`, projectID, d.RunID).Scan(&run.Branch, &run.CommitSHA, &run.Environment); err != nil {
		return nil, "", "", mapErr(err)
	}
	type historyItem struct {
		Status      string    `json:"status"`
		DurationMs  int       `json:"durationMs"`
		Branch      string    `json:"branch"`
		CommitSHA   string    `json:"commitSha"`
		Environment string    `json:"environment"`
		StartedAt   time.Time `json:"startedAt"`
	}
	history := []historyItem{}
	decisions := []map[string]any{}
	if d.Result.StableTestID != nil {
		rows, err := s.db.Q(ctx).Query(ctx, `SELECT t.final_status, t.duration_ms, coalesce(r.branch, ''), coalesce(r.commit_sha, ''), coalesce(e.key, ''), r.started_at
			FROM test_results t JOIN runs r ON r.id = t.run_id LEFT JOIN environments e ON e.id = r.environment_id
			WHERE r.project_id = $1 AND t.stable_test_id = $2 AND t.id <> $3 AND r.deleted_at IS NULL
			ORDER BY r.started_at DESC, t.id LIMIT 20`, projectID, *d.Result.StableTestID, resultID)
		if err != nil {
			return nil, "", "", err
		}
		for rows.Next() {
			var h historyItem
			if err := rows.Scan(&h.Status, &h.DurationMs, &h.Branch, &h.CommitSHA, &h.Environment, &h.StartedAt); err != nil {
				rows.Close()
				return nil, "", "", err
			}
			h.StartedAt = h.StartedAt.UTC()
			history = append(history, h)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, "", "", err
		}
		rows, err = s.db.Q(ctx).Query(ctx, `SELECT e.type, e.payload->>'category', e.occurred_at
			FROM triage_events e JOIN test_results t ON t.id = e.test_result_id JOIN runs r ON r.id = t.run_id
			WHERE e.project_id = $1 AND t.stable_test_id = $2 AND e.type IN ('HYPOTHESIS_ACCEPTED','HYPOTHESIS_REJECTED')
			ORDER BY e.occurred_at DESC LIMIT 20`, projectID, *d.Result.StableTestID)
		if err != nil {
			return nil, "", "", err
		}
		for rows.Next() {
			var typ string
			var category *string
			var at time.Time
			if err := rows.Scan(&typ, &category, &at); err != nil {
				rows.Close()
				return nil, "", "", err
			}
			decisions = append(decisions, map[string]any{"type": typ, "category": category, "occurredAt": at.UTC()})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, "", "", err
		}
	}
	attempts := make([]map[string]any, 0, len(d.Attempts))
	lastError := ""
	for _, a := range d.Attempts {
		item := map[string]any{"attempt": a.Attempt, "status": a.Status, "durationMs": a.DurationMs, "artifacts": a.Artifacts}
		if a.Error != nil {
			if a.Error.Message != nil {
				item["message"] = cutQuery(*a.Error.Message, 4000)
				lastError = *a.Error.Message
			}
			if a.Error.Stack != nil {
				item["stack"] = cutQuery(*a.Error.Stack, 8000)
			}
		}
		attempts = append(attempts, item)
	}
	// The identity when resolved, else this result: a pointer printed with
	// %v is an address, which would make every request a new fingerprint.
	subject := "result:" + resultID
	if d.Result.StableTestID != nil {
		subject = "identity:" + *d.Result.StableTestID
	}
	fingerprintBytes := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s", subject, d.Result.FinalStatus, cutQuery(lastError, 1000))))
	fingerprint := hex.EncodeToString(fingerprintBytes[:])
	similar, err := s.similarFailures(ctx, projectID, resultID, d.Result.StableTestID, lastError)
	if err != nil {
		return nil, "", "", err
	}
	track, err := s.rulesTrackRecord(ctx, projectID)
	if err != nil {
		return nil, "", "", err
	}
	evidence := map[string]any{
		"failureContext":   map[string]any{"result": d.Result, "runId": d.RunID, "branch": run.Branch, "commitSha": run.CommitSHA, "environment": run.Environment, "attempts": attempts},
		"stableHistory":    history,
		"triageHistory":    decisions,
		"similarFailures":  similar,
		"rulesTrackRecord": track,
	}
	b, err := json.Marshal(evidence)
	return b, fingerprint, d.Result.FinalStatus, err
}

// errorKey is how two failures are judged to share an error: the first line
// of the message, lower-cased, digits and long hex ids (ports, timeouts, row
// ids, request ids) folded to "#", spaces collapsed, at most 200 characters.
// The same expression runs on both sides, in SQL.
const errorKey = `left(regexp_replace(regexp_replace(lower(split_part(%s, E'\n', 1)), '[0-9a-f]{8,}|[0-9]+', '#', 'g'), '\s+', ' ', 'g'), 200)`

// similarFailures are causes the team accepted for OTHER tests of the project
// that failed with the same error: "we have seen and explained this before".
// It starts from the project's accepted verdicts, a small set, so the cost
// does not grow with the number of runs.
func (s *service) similarFailures(ctx context.Context, projectID, resultID string, stableTestID *string, lastError string) ([]map[string]any, error) {
	out := []map[string]any{}
	if strings.TrimSpace(lastError) == "" {
		return out, nil
	}
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT e.payload->>'category', count(DISTINCT coalesce(t.stable_test_id::text, t.id::text)), min(t.display_name), max(e.occurred_at)
		  FROM triage_events e
		  JOIN test_results t ON t.id = e.test_result_id
		  JOIN runs r ON r.id = t.run_id AND r.deleted_at IS NULL
		  JOIN LATERAL (
		       SELECT a.error->>'message' AS m FROM test_result_attempts a
		        WHERE a.test_result_id = t.id AND a.error IS NOT NULL
		        ORDER BY a.attempt DESC LIMIT 1) la ON true
		 WHERE e.project_id = $1 AND e.type = 'HYPOTHESIS_ACCEPTED' AND e.payload->>'category' IS NOT NULL
		   AND t.id <> $2
		   -- Other tests only, when this one's identity is known; a result not
		   -- yet resolved (the worker resolves after ingest) excludes only itself.
		   AND ($3::uuid IS NULL OR t.stable_test_id IS DISTINCT FROM $3::uuid)
		   AND `+fmt.Sprintf(errorKey, "la.m")+` = `+fmt.Sprintf(errorKey, "$4::text")+`
		 GROUP BY 1 ORDER BY 2 DESC, 4 DESC LIMIT 5`, projectID, resultID, stableTestID, cutQuery(lastError, 4000))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var category, example string
		var tests int
		var last time.Time
		if err := rows.Scan(&category, &tests, &example, &last); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"category": category, "tests": tests, "example": example, "lastAcceptedAt": last.UTC()})
	}
	return out, rows.Err()
}

// rulesTrackRecord is how the team answered the rule-based hypotheses of this
// project, per category: accepted as proposed, or rejected / accepted with a
// different cause. The rules use it to calibrate their confidence.
func (s *service) rulesTrackRecord(ctx context.Context, projectID string) ([]map[string]any, error) {
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT h.category,
		       count(*) FILTER (WHERE e.type = 'HYPOTHESIS_ACCEPTED' AND coalesce(e.payload->>'category', h.category) = h.category),
		       count(*) FILTER (WHERE e.type = 'HYPOTHESIS_REJECTED' OR coalesce(e.payload->>'category', h.category) <> h.category)
		  FROM ai_hypotheses h
		  JOIN triage_events e ON e.hypothesis_id = h.id AND e.type IN ('HYPOTHESIS_ACCEPTED', 'HYPOTHESIS_REJECTED')
		 WHERE h.project_id = $1 AND h.model = 'rules-v1'
		 GROUP BY h.category`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var category string
		var accepted, rejected int
		if err := rows.Scan(&category, &accepted, &rejected); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"category": category, "accepted": accepted, "rejected": rejected})
	}
	return out, rows.Err()
}

func cutQuery(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ---- Identities -----------------------------------------------------------

// identitySelect joins each active identity with its worst flaky signal
// across environments and its last 30 outcomes.
const identitySelect = `
	SELECT i.id, i.canonical_leaf_title, i.canonical_file_path,
	       coalesce(f.verdict, 'insufficient_data'), f.flaky_score, coalesce(f.total_runs, 0),
	       i.status, i.merged_into_id,
	       coalesce((SELECT array_agg(t.final_status ORDER BY t.created_at DESC)
	                   FROM (SELECT t.final_status, t.created_at FROM test_results t JOIN runs r ON r.id = t.run_id WHERE t.stable_test_id = i.id AND r.deleted_at IS NULL ORDER BY t.created_at DESC LIMIT 30) t), '{}'),
	       coalesce(-f.flaky_score, 1) AS neg
	  FROM test_identities i
	  LEFT JOIN LATERAL (
	       SELECT verdict, flaky_score, total_runs FROM flaky_signals s
	        WHERE s.identity_id = i.id ORDER BY s.flaky_score DESC NULLS LAST, s.total_runs DESC LIMIT 1) f ON true`

func scanIdentity(row interface{ Scan(dest ...any) error }) (Identity, float64, error) {
	var it Identity
	var neg float64
	if err := row.Scan(&it.ID, &it.CanonicalTitle, &it.CanonicalFilePath, &it.Verdict, &it.FlakyScore, &it.TotalRuns, &it.Status, &it.MergedIntoID, &it.RecentStatuses, &neg); err != nil {
		return Identity{}, 0, err
	}
	if it.RecentStatuses == nil {
		it.RecentStatuses = []string{}
	}
	return it, neg, nil
}

func (s *service) Identities(ctx context.Context, projectID, view string, limit int, cur string) (Page[Identity], error) {
	if !isUUID(projectID) {
		return Page[Identity]{}, ErrNotFound
	}
	if view != "" && view != "flaky" && view != "all" {
		return Page[Identity]{}, fmt.Errorf("%w: view %q", ErrInvalid, view)
	}
	limit = clamp(limit, 20)
	fh := filterHash("identities", view)
	var afterNeg *float64
	var afterID *string
	if cur != "" {
		c, err := decodeCursor(cur, "identities", projectID, fh)
		if err != nil {
			return Page[Identity]{}, err
		}
		afterNeg, afterID = &c.Num, &c.ID
	}
	rows, err := s.db.Q(ctx).Query(ctx, identitySelect+`
		 WHERE i.project_id = $1 AND i.status = 'active'
		   AND ($2::bool = false OR coalesce(f.verdict, '') IN ('suspect', 'flaky', 'quarantine_suggested'))
		   AND ($3::float8 IS NULL OR (coalesce(-f.flaky_score, 1), i.id) > ($3, $4::uuid))
		 ORDER BY neg, i.id
		 LIMIT $5`, projectID, view == "flaky", afterNeg, afterID, limit+1)
	if err != nil {
		return Page[Identity]{}, err
	}
	defer rows.Close()
	var items []Identity
	var lastNeg float64
	for rows.Next() {
		it, neg, err := scanIdentity(rows)
		if err != nil {
			return Page[Identity]{}, err
		}
		items = append(items, it)
		if len(items) == limit {
			lastNeg = neg
		}
	}
	if err := rows.Err(); err != nil {
		return Page[Identity]{}, err
	}
	page := Page[Identity]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.NextCursor = encodeCursor(cursor{Kind: "identities", Project: projectID, Filter: fh, Num: lastNeg, ID: page.Items[limit-1].ID})
	}
	if page.Items == nil {
		page.Items = []Identity{}
	}
	return page, nil
}

func (s *service) Identity(ctx context.Context, projectID, identityID string) (Identity, error) {
	if !isUUID(projectID) || !isUUID(identityID) {
		return Identity{}, ErrNotFound
	}
	it, _, err := scanIdentity(s.db.Q(ctx).QueryRow(ctx, identitySelect+` WHERE i.project_id = $1 AND i.id = $2`, projectID, identityID))
	return it, mapErr(err)
}

// IdentityRuns — runs in which this identity has a result, newest first;
// index test_results_stable_created (§8.9).
func (s *service) IdentityRuns(ctx context.Context, projectID, identityID string, limit int, cur string) (Page[Run], error) {
	if !isUUID(projectID) || !isUUID(identityID) {
		return Page[Run]{}, ErrNotFound
	}
	if _, err := s.Identity(ctx, projectID, identityID); err != nil {
		return Page[Run]{}, err
	}
	limit = clamp(limit, 20)
	fh := filterHash("identity-runs", identityID)
	var afterTime *time.Time
	var afterID *string
	if cur != "" {
		c, err := decodeCursor(cur, "identity-runs", projectID, fh)
		if err != nil {
			return Page[Run]{}, err
		}
		t, err := time.Parse(time.RFC3339Nano, c.Time)
		if err != nil {
			return Page[Run]{}, ErrBadCursor
		}
		afterTime, afterID = &t, &c.ID
	}
	rows, err := s.db.Q(ctx).Query(ctx, runSelect+`
		 WHERE r.project_id = $1 AND r.deleted_at IS NULL
		   AND EXISTS (SELECT 1 FROM test_results t WHERE t.run_id = r.id AND t.stable_test_id = $2)
		   AND ($3::timestamptz IS NULL OR (r.started_at, r.id) < ($3, $4::uuid))
		 ORDER BY r.started_at DESC, r.id DESC
		 LIMIT $5`, projectID, identityID, afterTime, afterID, limit+1)
	if err != nil {
		return Page[Run]{}, err
	}
	defer rows.Close()
	var items []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return Page[Run]{}, err
		}
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return Page[Run]{}, err
	}
	page := Page[Run]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		last := page.Items[limit-1]
		page.NextCursor = encodeCursor(cursor{Kind: "identity-runs", Project: projectID, Filter: fh, Time: last.StartedAt.Format(time.RFC3339Nano), ID: last.ID})
	}
	if page.Items == nil {
		page.Items = []Run{}
	}
	return page, nil
}

// ---- Metrics (admin CLI / future dashboard) --------------------------------

func (s *service) CategoryTrend(ctx context.Context, projectID string, since time.Time) ([]TrendBucket, error) {
	if !isUUID(projectID) {
		return nil, ErrNotFound
	}
	rows, err := s.db.Q(ctx).Query(ctx, `
		-- Weeks start Monday 00:00 UTC whatever the session timezone: the bucket
		-- is part of the contract, not of the connection's TimeZone setting.
		SELECT date_trunc('week', coalesce(t.first_failed_at, t.failure_observed_at) AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AS week, coalesce(t.failure_category, 'unknown'), count(*)
		  FROM test_results t JOIN runs r ON r.id = t.run_id
		 WHERE r.project_id = $1 AND t.failure_observed_at >= $2 AND r.deleted_at IS NULL
		 GROUP BY 1, 2 ORDER BY 1, 2`, projectID, since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrendBucket
	for rows.Next() {
		var b TrendBucket
		if err := rows.Scan(&b.Week, &b.Category, &b.Count); err != nil {
			return nil, err
		}
		b.Week = b.Week.UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *service) Triage(ctx context.Context, projectID string, since time.Time) (TriageMetrics, error) {
	if !isUUID(projectID) {
		return TriageMetrics{}, ErrNotFound
	}
	var m TriageMetrics
	var ttrc, first *float64
	err := s.db.Q(ctx).QueryRow(ctx, `
		-- One pass over the window's failures and one over their triage
		-- events: per-failure subselects were 2 index probes × every failure
		-- (1.5 s at 100k failures, test/load); the grouped join is one scan.
		WITH failures AS (
			SELECT t.id, t.failure_observed_at
			  FROM test_results t JOIN runs r ON r.id = t.run_id
			 WHERE r.project_id = $1 AND t.failure_observed_at >= $2 AND r.deleted_at IS NULL
		), firsts AS (
			SELECT e.test_result_id,
			       min(e.occurred_at) FILTER (WHERE e.type = 'HYPOTHESIS_ACCEPTED') AS accepted_at,
			       min(e.occurred_at) FILTER (WHERE e.type = 'FAILURE_SEEN') AS seen_at
			  FROM triage_events e JOIN failures f ON f.id = e.test_result_id
			 GROUP BY e.test_result_id
		)
		SELECT count(*),
		       count(*) FILTER (WHERE accepted_at IS NOT NULL),
		       count(*) FILTER (WHERE seen_at IS NOT NULL),
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM accepted_at - failure_observed_at)) FILTER (WHERE accepted_at IS NOT NULL),
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM seen_at - failure_observed_at)) FILTER (WHERE seen_at IS NOT NULL)
		  FROM failures f LEFT JOIN firsts x ON x.test_result_id = f.id`, projectID, since.UTC()).Scan(&m.Failures, &m.Triaged, &m.Seen, &ttrc, &first)
	if err != nil {
		return TriageMetrics{}, err
	}
	if m.Failures > 0 {
		m.TriageCoverage = float64(m.Triaged) / float64(m.Failures)
		m.UntriagedRate = 1 - m.TriageCoverage
	}
	if ttrc != nil {
		m.TTRCMedian, m.HasTTRC = time.Duration(*ttrc*float64(time.Second)), true
	}
	if first != nil {
		m.TimeToFirstView, m.HasFirst = time.Duration(*first*float64(time.Second)), true
	}
	return m, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pg.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// ---- Release gate evidence (§6.8.4, consumed by testmgmt through cmd/api) ----

func (s *service) GateEvidence(ctx context.Context, projectID, branch string) (GateRun, bool, error) {
	if !isUUID(projectID) {
		return GateRun{}, false, ErrNotFound
	}
	var run GateRun
	var finished *time.Time
	var br *string
	err := s.db.Q(ctx).QueryRow(ctx, `
		SELECT id, branch, finished_at
		  FROM runs
		 WHERE project_id = $1 AND finished_at IS NOT NULL AND status IN ('passed', 'failed') AND deleted_at IS NULL
		   AND ($2 = '' OR branch = $2)
		 ORDER BY finished_at DESC, id DESC LIMIT 1`, projectID, branch).Scan(&run.RunID, &br, &finished)
	if err != nil {
		if errors.Is(err, pg.ErrNoRows) {
			return GateRun{}, false, nil
		}
		return GateRun{}, false, err
	}
	if br != nil {
		run.Branch = *br
	}
	if finished != nil {
		run.FinishedAt = finished.UTC()
	}
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT t.id, t.stable_test_id, t.final_status,
		       EXISTS (SELECT 1 FROM triage_events e
		                WHERE e.test_result_id = t.id
		                  AND e.type IN ('HYPOTHESIS_ACCEPTED', 'MARKED_FLAKY', 'MARKED_KNOWN_ISSUE', 'RESOLVED'))
		  FROM test_results t
		 WHERE t.run_id = $1
		 ORDER BY t.id`, run.RunID)
	if err != nil {
		return GateRun{}, false, err
	}
	defer rows.Close()
	run.Results = []GateResult{}
	for rows.Next() {
		var r GateResult
		var stable *string
		if err := rows.Scan(&r.ResultID, &stable, &r.FinalStatus, &r.Triaged); err != nil {
			return GateRun{}, false, err
		}
		if stable != nil {
			r.StableTestID = *stable
		}
		run.Results = append(run.Results, r)
		run.Total++
		if r.FinalStatus == "flaky_pass" {
			run.FlakyPass++
		}
	}
	return run, true, rows.Err()
}

// ROIFacts: two scans, the same shape as Triage — the window's failures
// joined once to their triage events, and the attempts of the window's
// flaky passes.
func (s *service) ROIFacts(ctx context.Context, projectID string, from, to time.Time) (ROIFacts, error) {
	if !isUUID(projectID) {
		return ROIFacts{}, ErrNotFound
	}
	var f ROIFacts
	var sum, median *float64
	err := s.db.Q(ctx).QueryRow(ctx, `
		WITH failures AS (
			SELECT t.id, t.failure_observed_at
			  FROM test_results t JOIN runs r ON r.id = t.run_id
			 WHERE r.project_id = $1 AND t.failure_observed_at >= $2 AND t.failure_observed_at < $3 AND r.deleted_at IS NULL
		), marks AS (
			SELECT e.test_result_id,
			       min(e.occurred_at) FILTER (WHERE e.type = 'HYPOTHESIS_ACCEPTED') AS accepted_at,
			       bool_or(e.type = 'MARKED_FLAKY') AS flaky
			  FROM triage_events e JOIN failures f ON f.id = e.test_result_id
			 GROUP BY e.test_result_id
		)
		SELECT count(*),
		       count(*) FILTER (WHERE accepted_at IS NOT NULL),
		       sum(greatest(extract(epoch FROM accepted_at - failure_observed_at), 0)) FILTER (WHERE accepted_at IS NOT NULL),
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY greatest(extract(epoch FROM accepted_at - failure_observed_at), 0)) FILTER (WHERE accepted_at IS NOT NULL),
		       count(*) FILTER (WHERE coalesce(flaky, false))
		  FROM failures f LEFT JOIN marks m ON m.test_result_id = f.id`,
		projectID, from.UTC(), to.UTC()).Scan(&f.Failures, &f.Triaged, &sum, &median, &f.MarkedFlaky)
	if err != nil {
		return ROIFacts{}, err
	}
	if sum != nil {
		f.TTRCSum = time.Duration(*sum * float64(time.Second))
	}
	if median != nil {
		f.TTRCMedian = time.Duration(*median * float64(time.Second))
	}
	var retryMs int64
	err = s.db.Q(ctx).QueryRow(ctx, `
		SELECT coalesce(sum(a.duration_ms), 0)
		  FROM test_result_attempts a
		  JOIN test_results t ON t.id = a.test_result_id
		  JOIN runs r ON r.id = t.run_id
		 WHERE r.project_id = $1 AND r.started_at >= $2 AND r.started_at < $3 AND r.deleted_at IS NULL
		   AND t.final_status = 'flaky_pass' AND a.status IN ('failed', 'timed_out', 'interrupted')`,
		projectID, from.UTC(), to.UTC()).Scan(&retryMs)
	if err != nil {
		return ROIFacts{}, err
	}
	f.FlakyRetry = time.Duration(retryMs) * time.Millisecond
	return f, nil
}

// MeterFacts: one row per project (projects with no activity included, as
// zeros — a day that drops to nothing is a fact too). Active tests fold a
// merged identity into the one it was merged into, so a merge moves the
// count exactly as a bill would see it; raw fingerprints are the distinct
// clientTestIds reporters sent over the same 30 days.
func (s *service) MeterFacts(ctx context.Context, day time.Time) ([]MeterFacts, error) {
	d := day.UTC()
	start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	from := end.AddDate(0, 0, -30)
	rows, err := s.db.Q(ctx).Query(ctx, `
		WITH window_results AS (
			SELECT r.project_id, t.stable_test_id, t.client_test_id
			  FROM test_results t JOIN runs r ON r.id = t.run_id
			 WHERE r.started_at >= $1 AND r.started_at < $3 AND r.deleted_at IS NULL
		), active AS (
			SELECT w.project_id,
			       count(DISTINCT coalesce(i.merged_into_id, i.id)) AS active_tests,
			       count(DISTINCT w.client_test_id) AS raw_fingerprints
			  FROM window_results w LEFT JOIN test_identities i ON i.id = w.stable_test_id
			 GROUP BY w.project_id
		), corrections AS (
			SELECT project_id,
			       count(*) FILTER (WHERE action = 'merge') AS merges,
			       count(*) FILTER (WHERE action = 'undo_merge') AS undo_merges,
			       count(*) FILTER (WHERE action = 'split') AS splits
			  FROM identity_audit WHERE at >= $2 AND at < $3 GROUP BY project_id
		), reviews AS (
			SELECT project_id, count(*) AS decisions
			  FROM review_queue_items WHERE decided_at >= $2 AND decided_at < $3 GROUP BY project_id
		), volume AS (
			SELECT r.project_id, count(DISTINCT r.id) AS runs, count(t.id) AS results
			  FROM runs r LEFT JOIN test_results t ON t.run_id = r.id
			 WHERE r.started_at >= $2 AND r.started_at < $3 AND r.deleted_at IS NULL GROUP BY r.project_id
		), storage AS (
			SELECT project_id, sum(coalesce(actual_bytes, declared_bytes)) AS bytes
			  FROM artifacts WHERE status = 'verified' AND expires_at > $3 AND created_at < $3 GROUP BY project_id
		)
		SELECT p.id, w.org_id,
		       coalesce(a.active_tests, 0), coalesce(a.raw_fingerprints, 0),
		       coalesce(c.merges, 0), coalesce(c.undo_merges, 0), coalesce(c.splits, 0), coalesce(rv.decisions, 0),
		       coalesce(v.runs, 0), coalesce(v.results, 0), coalesce(st.bytes, 0)
		  FROM projects p JOIN workspaces w ON w.id = p.workspace_id
		  JOIN organizations o ON o.id = w.org_id AND o.deleted_at IS NULL -- nor is a deleted organization's
		  LEFT JOIN active a ON a.project_id = p.id
		  LEFT JOIN corrections c ON c.project_id = p.id
		  LEFT JOIN reviews rv ON rv.project_id = p.id
		  LEFT JOIN volume v ON v.project_id = p.id
		  LEFT JOIN storage st ON st.project_id = p.id
		 WHERE p.deleted_at IS NULL -- a deleted project is not billed while it waits for its purge
		 ORDER BY p.id`, from, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MeterFacts
	for rows.Next() {
		var m MeterFacts
		if err := rows.Scan(&m.ProjectID, &m.OrgID, &m.ActiveTests, &m.RawFingerprints, &m.Merges, &m.UndoMerges, &m.Splits,
			&m.ReviewDecisions, &m.Runs, &m.Results, &m.ArtifactBytes); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *service) FailuresAwaitingEmbedding(ctx context.Context, model string, since time.Duration, limit int) ([]FailureForEmbedding, error) {
	if model == "" || limit < 1 || limit > 500 || since <= 0 {
		return nil, ErrInvalid
	}
	// Walks the partial index on failure_observed_at (0010): failed results
	// only, newest first; the vector check is a primary-key probe.
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT r.project_id::text, t.id::text, t.display_name, coalesce(t.identity_raw->>'filePath', ''), t.final_status,
		       coalesce(e.key, ''), la.message, la.stack
		  FROM test_results t
		  JOIN runs r ON r.id = t.run_id AND r.deleted_at IS NULL
		  JOIN projects p ON p.id = r.project_id AND p.deleted_at IS NULL
		  LEFT JOIN environments e ON e.id = r.environment_id
		  JOIN LATERAL (
		       SELECT a.error->>'message' AS message, coalesce(a.error->>'stack', '') AS stack
		         FROM test_result_attempts a
		        WHERE a.test_result_id = t.id AND coalesce(a.error->>'message', '') <> ''
		        ORDER BY a.attempt DESC LIMIT 1) la ON true
		 WHERE t.failure_observed_at IS NOT NULL AND t.failure_observed_at > now() - $2::interval
		   AND t.final_status IN ('failed', 'timed_out', 'interrupted')
		   AND NOT EXISTS (SELECT 1 FROM failure_embeddings f
		                    WHERE f.project_id = r.project_id AND f.test_result_id = t.id AND f.model = $1)
		 ORDER BY t.failure_observed_at DESC
		 LIMIT $3`, model, fmt.Sprintf("%d seconds", int64(since.Seconds())), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FailureForEmbedding{}
	for rows.Next() {
		var f FailureForEmbedding
		var name, file, status, env, message, stack string
		if err := rows.Scan(&f.ProjectID, &f.ResultID, &name, &file, &status, &env, &message, &stack); err != nil {
			return nil, err
		}
		f.Evidence, err = json.Marshal(map[string]any{"failureContext": map[string]any{
			"result":      map[string]any{"displayName": name, "filePath": file, "finalStatus": status},
			"environment": env,
			"attempts":    []map[string]any{{"status": "failed", "message": cutQuery(message, 4000), "stack": cutQuery(stack, 8000)}},
		}})
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
