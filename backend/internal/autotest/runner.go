package autotest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/llm"
	"github.com/vinh/automation-testing-platform/backend/internal/platform/queue"
	"github.com/vinh/automation-testing-platform/backend/internal/tenancy"
)

// userError is a failure to tell the tester as it is: retrying cannot fix
// it. Anything else (the checker or the model unreachable) is retried by
// the queue, and told on the last attempt.
type userError struct{ msg string }

func (e *userError) Error() string { return e.msg }

func tell(format string, a ...any) error { return &userError{fmt.Sprintf(format, a...)} }

func told(err error) (string, bool) {
	var u *userError
	if errors.As(err, &u) {
		return u.msg, true
	}
	return "", false
}

// lastWord is what a job stores when it gives up: the user error, or what
// the last retry met.
func lastWord(err error, job queue.Job) (string, bool) {
	if msg, ok := told(err); ok {
		return msg, true
	}
	if job.Attempts >= job.MaxAttempts {
		return "The checker or the AI service could not be reached: " + err.Error(), true
	}
	return "", false
}

func randomText() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// outside is ctx without the job's transaction, for progress that should
// show at once (a run that started) — the job's own writes commit at its end.
func outside() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

func llmMessage(err error, acct llm.Account) string {
	switch {
	case errors.Is(err, llm.ErrKey):
		return "The API key was rejected by " + llm.Label(acct.Provider) + ". Check it under Team → AI settings (or LLM_API_KEY on the server)."
	case errors.Is(err, llm.ErrQuota):
		return "The " + llm.Label(acct.Provider) + " account behind this key is out of credit or over its spending limit. Add credit there, or use another key under Team → AI settings."
	case errors.Is(err, llm.ErrModel):
		return "This key cannot use " + acct.Model + ". Pick another model under Team → AI settings."
	case errors.Is(err, llm.ErrRefused):
		return "The model declined this request. Rephrase the description and try again."
	case errors.Is(err, llm.ErrTruncated):
		return "The answer was too long and got cut off. Ask for fewer cases."
	}
	return ""
}

// --------------------------------------------------------------- sign-in

func (s *service) markLogin(ctx context.Context, accountID, status, msg string, steps []Step) error {
	var raw []byte
	if steps != nil {
		raw = stepsJSON(steps)
	}
	_, err := s.DB.Q(ctx).Exec(ctx, `UPDATE environment_accounts SET login_status = $2, login_error = $3,
		login_steps = coalesce($4::jsonb, login_steps), login_checked_at = clock_timestamp() WHERE id = $1`, accountID, status, cut(msg, 1000), raw)
	return err
}

// findLogin writes the sign-in steps from the sign-in page — with a model
// when the organization has an AI key, by fixed rules otherwise
// (login_rules.go) — then proves them: a session must sign in with them.
func (s *service) findLogin(ctx context.Context, orgID string, env tenancy.Environment, a Account) ([]Step, error) {
	if s.Browser == nil {
		return nil, tell("the account has no sign-in steps and this server cannot find them: write them on the account")
	}
	var acct llm.Account
	useAI := false
	if s.LLM != nil && s.Keys != nil {
		var err error
		if acct, _, useAI, err = s.Keys.Credentials(ctx, orgID); err != nil {
			return nil, err
		}
	}
	start := env.BaseURL
	if a.LoginURL != "" {
		var err error
		if start, err = resolveTarget(env.BaseURL, a.LoginURL); err != nil {
			return nil, tell("sign-in page: %v", err)
		}
	}
	sess, _, err := s.Browser.Open(ctx, env.BaseURL, nil, Variant{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close(context.WithoutCancel(ctx)) }()
	o, err := sess.Run(ctx, []Step{{Do: "goto", Value: start}}, nil)
	var view View
	if err == nil && o.OK {
		view, err = sess.Look(ctx, false)
	}
	if err != nil {
		return nil, err
	}
	if !o.OK {
		return nil, tell("the sign-in page %s did not open: %s", start, o.Results[len(o.Results)-1].Error)
	}
	var steps []Step
	if useAI {
		res, err := s.LLM.JSON(ctx, llm.Request{Account: acct, System: loginSystem, User: loginPrompt(view), Schema: loginSchema, MaxTokens: 8000})
		if err != nil {
			if msg := llmMessage(err, acct); msg != "" {
				return nil, tell("%s", msg)
			}
			return nil, err
		}
		var note string
		if steps, note, err = parseLogin(res.JSON); err != nil {
			return nil, tell("the model's answer did not have the sign-in shape")
		}
		if steps == nil {
			return nil, tell("no sign-in steps found on %s: %s", view.URL, note)
		}
	} else {
		if steps, err = s.loginStepsByRules(ctx, sess, a, view); err != nil {
			return nil, err
		}
	}
	pw, err := s.password(ctx, a)
	if err != nil {
		return nil, tell("%v", err)
	}
	proof, lr, err := s.Browser.Open(ctx, env.BaseURL, &Login{URL: start, Steps: steps, Vars: map[string]string{VarUsername: a.Username, VarPassword: pw}}, Variant{})
	if err != nil {
		return nil, err
	}
	_ = proof.Close(context.WithoutCancel(ctx))
	if !lr.LoggedIn {
		return nil, tell("the sign-in steps found did not sign in: %s", lr.Error)
	}
	return steps, nil
}

// ensureLogin returns how a session signs in as a — finding the steps first
// when there are none.
func (s *service) ensureLogin(ctx context.Context, orgID string, env tenancy.Environment, a Account) (*Login, error) {
	if len(a.LoginSteps) == 0 {
		steps, err := s.findLogin(ctx, orgID, env, a)
		if err != nil {
			if msg, ok := told(err); ok {
				if merr := s.markLogin(ctx, a.ID, LoginFailed, msg, nil); merr != nil {
					return nil, merr
				}
			}
			return nil, err
		}
		if err := s.markLogin(ctx, a.ID, LoginOK, "", steps); err != nil {
			return nil, err
		}
		a.LoginSteps = steps
	}
	return s.login(ctx, env.BaseURL, a)
}

func (s *service) LoginWorker(concurrency int) *queue.Worker {
	return &queue.Worker{Queue: s.q, DB: s.DB, Kind: JobLogin, Handle: s.runLogin, Concurrency: concurrency, Lease: 15 * time.Minute, Poll: 2 * time.Second}
}

func (s *service) runLogin(ctx context.Context, job queue.Job) error {
	var p struct {
		AccountID string `json:"accountId"`
		OrgID     string `json:"orgId"`
	}
	if err := json.Unmarshal(job.Payload, &p); err != nil || !uuidRe.MatchString(p.AccountID) || !uuidRe.MatchString(p.OrgID) {
		return nil
	}
	a, err := scanAccount(s.DB.Q(ctx).QueryRow(ctx, `SELECT `+accountColumns+` FROM environment_accounts WHERE id = $1 FOR UPDATE`, p.AccountID))
	if errors.Is(err, ErrNotFound) || (err == nil && a.LoginStatus != LoginFinding) {
		return nil
	}
	if err != nil {
		return err
	}
	env, err := s.siteEnvironment(ctx, a.ProjectID, a.EnvironmentID)
	if err != nil {
		return s.markLogin(ctx, a.ID, LoginFailed, "the environment has no address any more", nil)
	}
	steps, err := s.findLogin(ctx, p.OrgID, env, a)
	if err != nil {
		if msg, final := lastWord(err, job); final {
			return s.markLogin(ctx, a.ID, LoginFailed, msg, nil)
		}
		return err
	}
	return s.markLogin(ctx, a.ID, LoginOK, "", steps)
}

// open starts a session on the case's start page — on the variant's browser
// and device (QĐ-19) — signed in when account
// is set. vars gets the account's sign-in values.
func (s *service) open(ctx context.Context, orgID string, env tenancy.Environment, target, account string, vars map[string]string, on Variant) (Session, Outcome, error) {
	start, err := Substitute(target, vars)
	if err == nil {
		start, err = resolveTarget(env.BaseURL, start)
	}
	if err != nil {
		return nil, Outcome{}, tell("the start page: %v", err)
	}
	var login *Login
	var acct Account
	if account != "" {
		acct, err = s.account(ctx, string(env.ProjectID), string(env.ID), account)
		if errors.Is(err, ErrNotFound) {
			return nil, Outcome{}, tell("the test account %q is no longer on %s", account, env.Key)
		}
		if err != nil {
			return nil, Outcome{}, err
		}
		if login, err = s.ensureLogin(ctx, orgID, env, acct); err != nil {
			if msg, ok := told(err); ok {
				return nil, Outcome{}, tell("could not sign in as %q: %s", account, msg)
			}
			return nil, Outcome{}, err
		}
		for k, v := range login.Vars {
			vars[k] = v
		}
	}
	if s.Browser == nil {
		return nil, Outcome{}, errors.New("autotest: no checker configured in this process")
	}
	sess, lr, err := s.Browser.Open(ctx, env.BaseURL, login, on)
	if err != nil {
		return nil, Outcome{}, err
	}
	if !lr.LoggedIn {
		_ = sess.Close(context.WithoutCancel(ctx))
		if acct.ID == "" {
			return nil, Outcome{}, tell("the checker did not sign in: %s", lr.Error)
		}
		if err := s.markLogin(ctx, acct.ID, LoginFailed, lr.Error, nil); err != nil {
			return nil, Outcome{}, err
		}
		return nil, Outcome{}, tell("could not sign in as %q: %s", account, lr.Error)
	}
	if account != "" && acct.LoginStatus != LoginOK {
		if err := s.markLogin(ctx, acct.ID, LoginOK, "", nil); err != nil {
			return nil, Outcome{}, err
		}
	}
	o, err := sess.Run(ctx, []Step{{Do: "goto", Value: start}}, vars)
	if err != nil {
		_ = sess.Close(context.WithoutCancel(ctx))
		return nil, Outcome{}, err
	}
	return sess, o, nil
}

// ------------------------------------------------------------------ drafts

func (s *service) DraftWorker(concurrency int) *queue.Worker {
	// Reading the page, up to two streamed answers of up to 32k tokens, and
	// the tries (TrialTime) when asked for.
	return &queue.Worker{Queue: s.q, DB: s.DB, Kind: JobDraft, Handle: s.runDraft, Concurrency: concurrency, Lease: 30 * time.Minute, Poll: 2 * time.Second}
}

func (s *service) runDraft(ctx context.Context, job queue.Job) error {
	var p struct {
		DraftID   string `json:"draftId"`
		ProjectID string `json:"projectId"`
		OrgID     string `json:"orgId"`
	}
	if err := json.Unmarshal(job.Payload, &p); err != nil || !uuidRe.MatchString(p.DraftID) || !uuidRe.MatchString(p.ProjectID) || !uuidRe.MatchString(p.OrgID) {
		return nil
	}
	q := s.DB.Q(ctx)
	// Not locked FOR UPDATE: the drafts are written outside the job's
	// transaction while they are tried (see publish), which a row lock held
	// by that transaction would block. The queue's lease keeps a second
	// worker off the job; a retry finds it queued or trying and starts over.
	d, err := scanDraft(q.QueryRow(ctx, `SELECT `+draftColumns+` FROM auto_drafts WHERE id = $1 AND project_id = $2`, p.DraftID, p.ProjectID))
	if errors.Is(err, ErrNotFound) || (err == nil && d.Status != StatusQueued && d.Status != StatusTrying) {
		return nil
	}
	if err != nil {
		return err
	}
	fail := func(msg string) error {
		_, err := q.Exec(ctx, `UPDATE auto_drafts SET status = 'error', error = $2, finished_at = clock_timestamp() WHERE id = $1`, d.ID, cut(msg, 1000))
		return err
	}
	if s.LLM == nil || s.Keys == nil {
		return errors.New("autotest: no model configured in this process")
	}
	acct, source, ok, err := s.Keys.Credentials(ctx, p.OrgID)
	if err != nil {
		return err
	}
	if !ok {
		return fail("No API key: an organization admin adds one under Team → AI settings, or the server operator sets LLM_API_KEY.")
	}
	env, err := s.siteEnvironment(ctx, d.ProjectID, d.EnvironmentID)
	if err != nil {
		return fail("The environment is gone or has no address.")
	}
	var view *View
	if s.Browser != nil {
		vars := withBuiltins(d.Inputs, nil)
		sess, o, err := s.open(ctx, p.OrgID, env, d.Target, d.Account, vars, Variant{})
		if err == nil {
			if o.OK {
				v, lerr := sess.Look(ctx, false)
				if lerr == nil {
					view = &v
				}
				err = lerr
			}
			_ = sess.Close(context.WithoutCancel(ctx))
		}
		if err != nil {
			// A sign-in that does not work would have the model draft cases
			// for the sign-in page: say so instead.
			if msg, ok := told(err); ok && d.Account != "" && strings.Contains(msg, "sign in") {
				return fail(msg)
			}
			if _, ok := told(err); !ok && job.Attempts < job.MaxAttempts {
				return err
			}
			view = nil // drafted from the description; page_read says so
		}
	}
	user := draftPrompt(d, view)
	res, err := s.LLM.JSON(ctx, llm.Request{Account: acct, System: draftSystem, User: user, Schema: draftSchema, MaxTokens: 32000})
	if err != nil {
		if msg := llmMessage(err, acct); msg != "" {
			return fail(msg)
		}
		if job.Attempts < job.MaxAttempts {
			return err
		}
		return fail("The AI service could not be reached: " + err.Error())
	}
	tree := ""
	if view != nil {
		tree = view.Tree
	}
	// Tried, a check's text the model left in "expected" is tried as its
	// value: the site tells whether the guess holds.
	trying := d.Try && s.Browser != nil
	guessed := map[[2]string]bool{}
	added := map[string]string{} // title → the check's placeholder text
	if trying {
		res.JSON = addChecks(takeExpected(res.JSON, guessed), added)
	}
	startTitle := ""
	if view != nil {
		startTitle = view.Title
	}
	drafts, rejected, err := parseDrafts(res.JSON, d.Count, d.Inputs, d.Account != "", tree, d.Target)
	if err != nil {
		return fail(err.Error())
	}
	drafts, rejected = dropStartChecks(drafts, rejected, startTitle)
	inTok, outTok, served := res.InputTokens, res.OutputTokens, res.ServedBy(acct.Model)
	// One more turn with the reasons: a model fixes most of what it is told
	// is wrong. The fix is a bonus; any trouble keeps the first answer.
	if len(rejected) > 0 && len(drafts) < d.Count {
		fix, err := s.LLM.JSON(ctx, llm.Request{Account: acct, System: draftSystem, User: repairPrompt(user, res.JSON, rejected, d.Count-len(drafts)), Schema: draftSchema, MaxTokens: 32000})
		if err == nil {
			inTok, outTok = inTok+fix.InputTokens, outTok+fix.OutputTokens
			if trying {
				fix.JSON = addChecks(takeExpected(fix.JSON, guessed), added)
			}
			if fixed, still, err := parseDrafts(fix.JSON, d.Count-len(drafts), d.Inputs, d.Account != "", tree, d.Target); err == nil {
				fixed, still = dropStartChecks(fixed, still, startTitle)
				drafts, rejected = mergeFixes(drafts, rejected, fixed, still)
			}
		}
	}
	if trying {
		// The drafts are shown now, each try's outcome as it ends: with a
		// local model the tries take many minutes, the drafts one call.
		rj, _ := json.Marshal(rejected)
		publish := func() {
			b, err := json.Marshal(drafts)
			if err != nil {
				return
			}
			octx, cancel := outside()
			defer cancel()
			_, _ = s.DB.Q(octx).Exec(octx, `UPDATE auto_drafts SET status = 'trying', drafts = $2, rejected = $3, page_read = $4, provider = $5, model = $6, key_source = $7
				WHERE id = $1 AND status IN ('queued', 'trying')`, d.ID, b, rj, view != nil, acct.Provider, served, source)
		}
		publish()
		in, out, err := s.tryDrafts(ctx, p.OrgID, d, drafts, publish)
		if err != nil {
			return err
		}
		inTok, outTok = inTok+in, outTok+out
		drafts, rejected = keepFoundChecks(drafts, rejected, added)
		noteGuesses(drafts, guessed)
	}
	b, err := json.Marshal(drafts)
	if err != nil {
		return err
	}
	rj, err := json.Marshal(rejected)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE auto_drafts SET status = 'done', drafts = $2, page_read = $3, provider = $4, model = $5, key_source = $6,
		input_tokens = $7, output_tokens = $8, rejected = $9, finished_at = clock_timestamp() WHERE id = $1`,
		d.ID, b, view != nil, acct.Provider, served, source, inTok, outTok, rj)
	return err
}

// dropStartChecks drops from each draft the checks that hold whatever its
// steps do — an address check for "/" (every address has one), and after a
// click or Enter a title the start page (startTitle) already has — and
// rejects a draft left with no check: it would pass without proving
// anything. A case that only looks may check the start page's title.
func dropStartChecks(drafts []Draft, rejected []Rejection, startTitle string) ([]Draft, []Rejection) {
	out := drafts[:0]
	for _, d := range drafts {
		var gone []string
		sent := false // a check of the start page's title is the point of a case that only looks
		kept := d.Steps[:0]
		for _, s := range d.Steps {
			v := strings.TrimSpace(s.Value)
			holds := s.Do == "expect_url" && (strings.Trim(v, "/") == "" || samePage(v, "/") && strings.Contains(v, "://")) ||
				sent && s.Do == "expect_title" && startTitle != "" && v != "" && strings.Contains(startTitle, v)
			if s.Do == "click" || s.Do == "press" && strings.EqualFold(v, "Enter") {
				sent = true
			}
			if holds {
				gone = append(gone, fmt.Sprintf("%s %q", s.Do, v))
				continue
			}
			kept = append(kept, s)
		}
		d.Steps = kept
		if len(gone) > 0 && !slices.ContainsFunc(d.Steps, isCheck) {
			if len(rejected) < MaxRejected {
				rejected = append(rejected, Rejection{Title: d.Title, Reason: fmt.Sprintf("its checks (%s) hold on the start page before any step, so they prove nothing — check what the steps change", strings.Join(gone, ", "))})
			}
			continue
		}
		out = append(out, d)
	}
	return out, rejected
}

// mergeFixes adds the fixed cases the tester does not have yet; a case
// stays rejected, with its latest reason, until a fix of it is kept.
func mergeFixes(drafts []Draft, rejected []Rejection, fixed []Draft, still []Rejection) ([]Draft, []Rejection) {
	titles := map[string]bool{}
	for _, d := range drafts {
		titles[d.Title] = true
	}
	for _, d := range fixed {
		if !titles[d.Title] {
			titles[d.Title] = true
			drafts = append(drafts, d)
		}
	}
	out := []Rejection{}
	seen := map[string]bool{}
	for _, r := range slices.Concat(still, rejected) {
		if !titles[r.Title] && !seen[r.Title] && len(out) < MaxRejected {
			seen[r.Title] = true
			out = append(out, r)
		}
	}
	return drafts, out
}

// TrialTime bounds the tries of one draft request, so the job ends well
// inside its lease; drafts not reached say so.
const TrialTime = 15 * time.Minute

// tryDrafts runs each draft once on the site, as a run would (no repairs),
// and records how it went on the draft.
// tried is called after each draft's try, its outcome set on drafts.
func (s *service) tryDrafts(ctx context.Context, orgID string, d DraftRequest, drafts []Draft, tried func()) (int64, int64, error) {
	tctx, cancel := context.WithTimeout(ctx, TrialTime)
	defer cancel()
	run := Run{ProjectID: d.ProjectID, OrgID: orgID, EnvironmentID: d.EnvironmentID}
	var inTok, outTok int64
	try := func(title string, steps []Step) (caseOutcome, *Trial, error) {
		o, err := s.execute(tctx, run, RunCase{Title: title, Spec: Spec{ProjectID: d.ProjectID, Target: d.Target, Account: d.Account, Inputs: d.Inputs, Steps: steps}})
		if err != nil {
			return o, nil, err
		}
		tr := &Trial{Status: o.status, Error: o.err}
		for j, r := range o.results {
			if r.Status == "failed" {
				tr.Step, tr.Error = j+1, r.Error
				break
			}
		}
		tr.Error = cut(tr.Error, 1000)
		return o, tr, nil
	}
	for i := range drafts {
		if i > 0 && tried != nil {
			tried() // the one before ended
		}
		if tctx.Err() != nil {
			drafts[i].Trial = &Trial{Status: CaseError, Error: "Not tried: the time for tries ran out."}
			continue
		}
		o, tr, err := try(drafts[i].Title, drafts[i].Steps)
		if err != nil {
			if ctx.Err() != nil {
				return inTok, outTok, ctx.Err()
			}
			drafts[i].Trial = &Trial{Status: CaseError, Error: cut("The try could not finish: "+err.Error(), 1000)}
			continue
		}
		drafts[i].Trial = tr
		// The actions ran and a text check failed: the model guessed the
		// text before it saw this page. One look at it, and one more try.
		k := tr.Step - 1
		if tr.Status != CaseFailed || k < 0 || k >= len(o.results) || o.results[k].Kind != "assert" || o.failureView == nil || !lookable(drafts[i].Steps, k) {
			continue
		}
		value, reason, in, out := s.lookAgain(tctx, orgID, drafts[i], k, tr.Error, *o.failureView)
		inTok, outTok = inTok+int64(in), outTok+int64(out)
		if value == "" {
			value, reason = stoppedAt(drafts[i].Steps, k, *o.failureView)
		}
		if value == "" {
			continue
		}
		steps := slices.Clone(drafts[i].Steps)
		was := steps[k].Value
		steps[k].Value = value
		where := ""
		// Not in the page's text but in the browser's message on a field:
		// the check reads that field.
		if f, ok := refusedWith(*o.failureView, value); ok && steps[k].Do == "expect_text" && !strings.Contains(o.failureView.Tree, value) {
			steps[k].By, steps[k].Role, steps[k].Name = "role", f.Role, f.Name
			where = fmt.Sprintf(" on %s %q", f.Role, f.Name)
		} else if steps[k].Do == "expect_text" && steps[k].By != "" && strings.Contains(o.failureView.Tree, value) {
			// Found in the page's text: read from the page, not from the
			// element the guess named.
			steps[k].By, steps[k].Role, steps[k].Name = "", "", ""
			where = " on the page"
		}
		if _, tr2, err := try(drafts[i].Title, steps); err == nil && tr2.Status == CasePassed {
			tr2.Note = cut(fmt.Sprintf("Step %d now looks for %q%s (it looked for %q), as the page showed after the steps: %s", k+1, value, where, was, reason), 1000)
			drafts[i].Steps, drafts[i].Trial = steps, tr2
		}
	}
	return inTok, outTok, nil
}

// takeExpected copies a text check's "expected" into its empty "value" —
// small models put the text there — and notes each (title, text) in
// guessed. An answer it cannot read is returned as it is.
func takeExpected(raw json.RawMessage, guessed map[[2]string]bool) json.RawMessage {
	var a struct {
		Cases []map[string]any `json:"cases"`
	}
	if json.Unmarshal(raw, &a) != nil {
		return raw
	}
	for _, c := range a.Cases {
		title, _ := c["title"].(string)
		steps, _ := c["steps"].([]any)
		for _, x := range steps {
			st, _ := x.(map[string]any)
			do, _ := st["do"].(string)
			value, _ := st["value"].(string)
			expected, _ := st["expected"].(string)
			expected = strings.TrimSpace(expected)
			if needsValue[do] && isCheck(Step{Do: do}) && strings.TrimSpace(value) == "" && expected != "" && len(expected) <= 200 {
				st["value"] = expected
				guessed[[2]string{cut(title, 300), expected}] = true
			}
		}
	}
	b, err := json.Marshal(a)
	if err != nil {
		return raw
	}
	return b
}

// addChecks gives a case that sends something (a click, or Enter) and checks
// nothing a page-wide expect_text to be found: its placeholder is what the
// model wrote as what should be seen, or the title, and is noted in added.
// The try then looks at the page the actions leave for the real value; see
// keepFoundChecks. An answer it cannot read is returned as it is.
func addChecks(raw json.RawMessage, added map[string]string) json.RawMessage {
	var a struct {
		Cases []map[string]any `json:"cases"`
	}
	if json.Unmarshal(raw, &a) != nil {
		return raw
	}
	for _, c := range a.Cases {
		title, _ := c["title"].(string)
		title = cut(title, 300)
		steps, _ := c["steps"].([]any)
		sends, checks, guess := false, false, ""
		for _, x := range steps {
			st, _ := x.(map[string]any)
			do, _ := st["do"].(string)
			value, _ := st["value"].(string)
			expected, _ := st["expected"].(string)
			if isCheck(Step{Do: do}) {
				checks = true
			}
			if do == "click" || do == "press" && strings.EqualFold(strings.TrimSpace(value), "Enter") {
				sends = true
			}
			if e := strings.TrimSpace(expected); e != "" && len(e) <= 200 && !strings.Contains(e, "{{") {
				guess = e
			}
		}
		if checks || !sends || title == "" || len(steps) >= MaxSteps {
			continue
		}
		if guess == "" {
			guess = title
		}
		c["steps"] = append(steps, map[string]any{"do": "expect_text", "by": "", "role": "", "name": "", "value": guess,
			"say": "What the page shows after the steps", "expected": guess})
		added[title] = guess
	}
	b, err := json.Marshal(a)
	if err != nil {
		return raw
	}
	return b
}

// keepFoundChecks keeps a draft that had a check added only when the try
// replaced its placeholder with a value seen on the page and then passed;
// the others are rejected as checking nothing, as they would be untried.
func keepFoundChecks(drafts []Draft, rejected []Rejection, added map[string]string) ([]Draft, []Rejection) {
	out := drafts[:0]
	for _, d := range drafts {
		guess, ok := added[d.Title]
		if !ok {
			out = append(out, d)
			continue
		}
		last := len(d.Steps) - 1
		if d.Trial != nil && d.Trial.Status == CasePassed && d.Steps[last].Value != guess {
			d.Steps[last].Say, d.Steps[last].Expected = "The page shows "+cut(d.Steps[last].Value, 200), ""
			d.Trial.Note = cut(fmt.Sprintf("Step %d was added: the case checked nothing. %s", last+1, d.Trial.Note), 1000)
			out = append(out, d)
			continue
		}
		if len(rejected) < MaxRejected {
			rejected = append(rejected, Rejection{Title: d.Title, Reason: "it checks nothing: no expect_* or check_* step says what the page should show, and the page after its steps showed nothing that proves it"})
		}
	}
	return out, rejected
}

// noteGuesses tells, on a tried draft, which check tried a text taken from
// "expected" — unless a second look already replaced it and said so.
func noteGuesses(drafts []Draft, guessed map[[2]string]bool) {
	for i := range drafts {
		tr := drafts[i].Trial
		if tr == nil || tr.Note != "" {
			continue
		}
		for k, st := range drafts[i].Steps {
			if guessed[[2]string{drafts[i].Title, st.Value}] && st.Value == st.Expected {
				tr.Note = cut(fmt.Sprintf("Step %d looks for %q, the text the model wrote as what should be seen; the try checked it on the site.", k+1, st.Value), 1000)
				break
			}
		}
	}
}

// lookable: step k is a text check (expect_text, expect_url, expect_title)
// that comes after an action, so the page it reads is the one the actions
// left. A case of checks only is not made to pass by copying the page.
func lookable(steps []Step, k int) bool {
	if !slices.Contains([]string{"expect_text", "expect_url", "expect_title"}, steps[k].Do) || strings.Contains(steps[k].Value, "{{") {
		return false
	}
	return slices.ContainsFunc(steps[:k], func(s Step) bool { return !isCheck(s) && s.Do != "wait" })
}

// lookAgain asks the model what on view proves what step k of the draft
// means to; "" when it finds nothing, or answers what view does not show.
func (s *service) lookAgain(ctx context.Context, orgID string, d Draft, k int, errText string, view View) (value, reason string, in, out int) {
	if s.LLM == nil || s.Keys == nil {
		return "", "", 0, 0
	}
	acct, _, ok, err := s.Keys.Credentials(ctx, orgID)
	if err != nil || !ok {
		return "", "", 0, 0
	}
	// What the case means to see, asked without the page.
	ir, err := s.LLM.JSON(ctx, llm.Request{Account: acct, System: intentSystem, User: intentPrompt(d, k), Schema: intentSchema, MaxTokens: 200})
	if err != nil {
		return "", "", 0, 0
	}
	in, out = int(ir.InputTokens), int(ir.OutputTokens)
	var intent struct {
		Expects string `json:"expects"`
	}
	if json.Unmarshal(ir.JSON, &intent) != nil {
		return "", "", in, out
	}
	res, err := s.LLM.JSON(ctx, llm.Request{Account: acct, System: checkSystem, User: checkPrompt(d, k, errText, view), Schema: checkSchema, MaxTokens: 2000})
	if err != nil {
		return "", "", in, out
	}
	in, out = in+int(res.InputTokens), out+int(res.OutputTokens)
	var a struct {
		TitleExpects string `json:"title_expects"`
		PageShows    string `json:"page_shows"`
		Value        string `json:"value"`
		Reason       string `json:"reason"`
	}
	if json.Unmarshal(res.JSON, &a) != nil || a.PageShows != intent.Expects || a.TitleExpects != a.PageShows {
		return "", "", in, out
	}
	value = strings.TrimSpace(a.Value)
	if value == "" || len(value) > 500 || strings.Contains(value, "{{") || value == d.Steps[k].Value || !shows(view, d.Steps[k].Do, value) {
		return "", "", in, out
	}
	return value, cut(strings.TrimSpace(a.Reason), 300), in, out
}

// shows: the page holds value where a check of that kind reads it.
func shows(v View, do, value string) bool {
	switch do {
	case "expect_url":
		return strings.Contains(v.URL, value)
	case "expect_title":
		return strings.Contains(v.Title, value)
	}
	if _, ok := refusedWith(v, value); ok && do == "expect_text" {
		return true
	}
	return strings.Contains(v.Tree, value)
}

// stoppedAt: when the steps before text check k sent a form (a click, or
// Enter) and the browser refused it, the first sentence of the message the
// user sees — that of the field the check names when it is refused, else
// of the first refused field, the one the browser stops at. "" otherwise:
// a form never sent proves nothing by its fields' messages.
func stoppedAt(steps []Step, k int, v View) (value, reason string) {
	if steps[k].Do != "expect_text" || len(v.Refused) == 0 || !slices.ContainsFunc(steps[:k], func(s Step) bool {
		return s.Do == "click" || s.Do == "press" && strings.EqualFold(strings.TrimSpace(s.Value), "Enter")
	}) {
		return "", ""
	}
	f := v.Refused[0]
	for _, r := range v.Refused {
		if steps[k].By != "" && strings.EqualFold(strings.TrimSpace(steps[k].Name), r.Name) {
			f = r
			break
		}
	}
	if !slices.Contains(Roles, f.Role) || strings.TrimSpace(f.Name) == "" || strings.TrimSpace(f.Message) == "" {
		return "", ""
	}
	// The first sentence stays when the typed value changes ("Please include
	// an '@' in the email address. 'x' is missing an '@'.").
	msg := strings.TrimSpace(f.Message)
	if i := strings.Index(msg, ". "); i > 0 {
		msg = msg[:i+1]
	}
	return cut(msg, 300), fmt.Sprintf("the browser would not send the form; %s %q says %q", f.Role, f.Name, cut(f.Message, 200))
}

// refusedWith: the field whose browser message holds value, when a step can
// name it by role.
func refusedWith(v View, value string) (Refused, bool) {
	for _, r := range v.Refused {
		if strings.Contains(r.Message, value) && slices.Contains(Roles, r.Role) && strings.TrimSpace(r.Name) != "" {
			return r, true
		}
	}
	return Refused{}, false
}

// ------------------------------------------------------------------- cases

func (s *service) CaseWorker(concurrency int) *queue.Worker {
	// Forty steps of up to ten seconds, a sign-in, and a few repairs.
	return &queue.Worker{Queue: s.q, DB: s.DB, Kind: JobCase, Handle: s.runCaseJob, Concurrency: concurrency, Lease: 20 * time.Minute, Poll: 2 * time.Second}
}

// caseOutcome is what a case run produced.
type caseOutcome struct {
	status      string
	results     []StepResult
	console     []string
	healed      int
	err         string
	finalShot   []byte
	failureShot []byte
	failureView *View // the page when the failing step ended
	tokensIn    int
	tokensOut   int
}

func (s *service) runCaseJob(ctx context.Context, job queue.Job) error {
	var p struct {
		RunID     string `json:"runId"`
		CaseID    string `json:"caseId"`
		Variant   string `json:"variant"` // "" in every job queued before QĐ-19
		ProjectID string `json:"projectId"`
	}
	if err := json.Unmarshal(job.Payload, &p); err != nil || !uuidRe.MatchString(p.RunID) || !uuidRe.MatchString(p.CaseID) || !uuidRe.MatchString(p.ProjectID) {
		return nil
	}
	q := s.DB.Q(ctx)
	rc, err := scanRunCase(q.QueryRow(ctx, `SELECT `+runCaseColumns+` FROM auto_run_cases c
		WHERE c.run_id = $1 AND c.case_id = $2 AND EXISTS (SELECT 1 FROM auto_runs r WHERE r.id = c.run_id AND r.project_id = $3)
		  AND c.variant = $4 FOR UPDATE`, p.RunID, p.CaseID, p.ProjectID, p.Variant), p.ProjectID)
	if errors.Is(err, ErrNotFound) {
		return nil // pruned or purged
	}
	if err != nil {
		return err
	}
	if rc.Status != CasePending {
		return s.finishRun(ctx, p.ProjectID, p.RunID)
	}
	run, err := scanRun(q.QueryRow(ctx, `SELECT `+runColumns+` FROM auto_runs WHERE id = $1`, p.RunID))
	if err != nil {
		return err
	}
	octx, cancel := outside()
	_, _ = s.DB.Q(octx).Exec(octx, `UPDATE auto_runs SET status = 'running', started_at = coalesce(started_at, now()) WHERE id = $1 AND status = 'queued'`, run.ID)
	cancel()
	started := time.Now()
	out, err := s.execute(ctx, run, rc)
	if err != nil {
		msg, final := lastWord(err, job)
		if !final {
			return err
		}
		out = caseOutcome{status: CaseError, err: msg}
	}
	if out.results == nil {
		out.results = []StepResult{}
	}
	for len(out.results) < len(rc.Spec.Steps) {
		out.results = append(out.results, StepResult{Status: "skipped"})
	}
	if out.console == nil {
		out.console = []string{}
	}
	results, _ := json.Marshal(out.results)
	console, _ := json.Marshal(out.console)
	if _, err := q.Exec(ctx, `UPDATE auto_run_cases SET status = $3, results = $4, console = $5, healed = $6, duration_ms = $7,
		error = $8, final_shot = $9, failure_shot = $10, finished_at = clock_timestamp() WHERE run_id = $1 AND case_id = $2 AND variant = $11`,
		run.ID, rc.CaseID, out.status, results, console, out.healed, int(time.Since(started).Milliseconds()),
		nullable(cut(out.err, 1000)), jpegOrNil(out.finalShot), jpegOrNil(out.failureShot), rc.Variant); err != nil {
		return err
	}
	if out.tokensIn > 0 || out.tokensOut > 0 {
		if _, err := q.Exec(ctx, `UPDATE auto_runs SET input_tokens = input_tokens + $2, output_tokens = output_tokens + $3 WHERE id = $1`,
			run.ID, out.tokensIn, out.tokensOut); err != nil {
			return err
		}
	}
	if s.Recorder != nil {
		done, err := scanRunCase(q.QueryRow(ctx, `SELECT `+runCaseColumns+` FROM auto_run_cases WHERE run_id = $1 AND case_id = $2 AND variant = $3`, run.ID, rc.CaseID, rc.Variant), p.ProjectID)
		if err != nil {
			return err
		}
		execID, err := s.Recorder.RecordCase(ctx, run, done, jpegOrNil(out.finalShot), jpegOrNil(out.failureShot))
		if err != nil {
			return err
		}
		if execID != "" {
			if _, err := q.Exec(ctx, `UPDATE auto_run_cases SET execution_id = $3 WHERE run_id = $1 AND case_id = $2 AND variant = $4`, run.ID, rc.CaseID, execID, rc.Variant); err != nil {
				return err
			}
		}
	}
	return s.finishRun(ctx, p.ProjectID, run.ID)
}

// healable: the element was not found or could not be used — the page may
// have changed. An expectation that failed is the case's finding, never
// repaired; neither is a page off the site or a bad variable.
func healable(kind string) bool { return kind == "locator" }

// execute runs one case. An error is the checker or a model out of reach
// (retried); everything about the case itself is in the outcome.
func (s *service) execute(ctx context.Context, run Run, rc RunCase) (caseOutcome, error) {
	env, err := s.siteEnvironment(ctx, run.ProjectID, run.EnvironmentID)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			return caseOutcome{status: CaseError, err: "The environment is gone or has no address."}, nil
		}
		return caseOutcome{}, err
	}
	spec := rc.Spec
	// A case that checks nothing passes whatever the site shows (seen in the
	// pilot: "start → /inbox" passed on a "Page not found" page). Cases saved
	// before drafts had to carry a check still exist, so the run says so
	// instead of counting it as passed.
	if !slices.ContainsFunc(spec.Steps, isCheck) {
		return caseOutcome{status: CaseError, err: "This case checks nothing, so it cannot pass: add an expect_* or check_* step that says what the page should show."}, nil
	}
	vars := withBuiltins(spec.Inputs, nil)
	on, err := ParseVariant(rc.Variant)
	if err != nil {
		return caseOutcome{status: CaseError, err: err.Error()}, nil
	}
	sess, opened, err := s.open(ctx, run.OrgID, env, spec.Target, spec.Account, vars, on)
	if err != nil {
		if msg, ok := told(err); ok {
			return caseOutcome{status: CaseError, err: msg}, nil
		}
		return caseOutcome{}, err
	}
	defer func() { _ = sess.Close(context.WithoutCancel(ctx)) }()
	out := caseOutcome{status: CasePassed, console: opened.Console}
	if !opened.OK {
		out.status, out.err = CaseError, "The start page did not open: "+opened.Results[len(opened.Results)-1].Error
		if opened.View != nil {
			out.failureShot = opened.View.Screenshot
		}
		return out, nil
	}
	healsLeft := 0
	if run.Heal && s.LLM != nil && s.Keys != nil {
		var used int
		if err := s.DB.Q(ctx).QueryRow(ctx, `SELECT coalesce(sum(healed), 0) FROM auto_run_cases WHERE run_id = $1`, run.ID).Scan(&used); err != nil {
			return caseOutcome{}, err
		}
		healsLeft = min(MaxHealsPerCase, MaxHealsPerRun-used)
	}
	for i, st := range spec.Steps {
		o, err := sess.Run(ctx, []Step{st}, vars)
		if err != nil {
			return caseOutcome{}, err
		}
		out.console = append(out.console, o.Console...)
		r := o.Results[0]
		if o.OK {
			out.results = append(out.results, StepResult{Status: "passed", Note: r.Note, Ms: r.Ms})
			continue
		}
		if healable(r.Kind) && healsLeft > 0 && o.View != nil {
			h, in, outTok := s.heal(ctx, run.OrgID, rc.Title, spec.Steps[:i], st, r.Error, *o.View, spec.Inputs, spec.Account != "")
			out.tokensIn, out.tokensOut = out.tokensIn+in, out.tokensOut+outTok
			if h != nil {
				healsLeft--
				o2, err := sess.Run(ctx, h.Steps, vars)
				if err != nil {
					return caseOutcome{}, err
				}
				out.console = append(out.console, o2.Console...)
				if o2.OK {
					ms := r.Ms
					for _, x := range o2.Results {
						ms += x.Ms
					}
					out.results = append(out.results, StepResult{Status: "passed", Ms: ms, Error: r.Error, Healed: h})
					out.healed++
					continue
				}
				last := o2.Results[len(o2.Results)-1]
				r.Error = fmt.Sprintf("%s (an AI repair — %s — failed too: %s)", r.Error, h.Reason, last.Error)
				if o2.View != nil {
					o.View = o2.View
				}
			}
		}
		out.results = append(out.results, StepResult{Status: "failed", Kind: r.Kind, Error: r.Error, Note: r.Note, Ms: r.Ms})
		out.status = CaseFailed
		if r.Kind == "input" || r.Kind == "page" {
			out.status = CaseError
		}
		out.err = fmt.Sprintf("Step %d: %s", i+1, r.Error)
		if o.View != nil {
			out.failureShot = o.View.Screenshot
			v := *o.View
			out.failureView = &v
		}
		break
	}
	if v, err := sess.Look(ctx, true); err == nil {
		out.finalShot = v.Screenshot
	}
	if len(out.console) > 50 {
		out.console = out.console[:50]
	}
	return out, nil
}

// heal asks the model for steps to put in place of one that lost its
// element; nil when it gives up, or on any trouble (a repair is a bonus).
func (s *service) heal(ctx context.Context, orgID, title string, done []Step, failed Step, errText string, view View, inputs map[string]string, account bool) (*Heal, int, int) {
	acct, _, ok, err := s.Keys.Credentials(ctx, orgID)
	if err != nil || !ok {
		return nil, 0, 0
	}
	res, err := s.LLM.JSON(ctx, llm.Request{Account: acct, System: healSystem, User: healPrompt(title, done, failed, errText, view), Schema: healSchema, MaxTokens: 8000})
	if err != nil {
		return nil, 0, 0
	}
	h, err := parseHeal(res.JSON, inputs, account)
	if err != nil {
		h = nil
	}
	return h, int(res.InputTokens), int(res.OutputTokens)
}

// finishRun closes the run when no case is left pending. The run row is
// locked first, so of two cases finishing together exactly one sees the
// other's result and closes it.
func (s *service) finishRun(ctx context.Context, projectID, runID string) error {
	q := s.DB.Q(ctx)
	run, err := scanRun(q.QueryRow(ctx, `SELECT `+runColumns+` FROM auto_runs WHERE id = $1 AND project_id = $2 FOR UPDATE`, runID, projectID))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if run.Status != RunQueued && run.Status != RunRunning {
		return nil
	}
	var pending, passed, failed, errored, healed int
	if err := q.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'pending'), count(*) FILTER (WHERE status = 'passed'),
		count(*) FILTER (WHERE status = 'failed'), count(*) FILTER (WHERE status = 'error'), coalesce(sum(healed), 0)
		FROM auto_run_cases WHERE run_id = $1`, runID).Scan(&pending, &passed, &failed, &errored, &healed); err != nil {
		return err
	}
	if pending > 0 {
		return nil
	}
	if _, err := q.Exec(ctx, `UPDATE auto_runs SET status = 'done', passed = $2, failed = $3, errored = $4, healed = $5,
		started_at = coalesce(started_at, clock_timestamp()), finished_at = clock_timestamp() WHERE id = $1`, runID, passed, failed, errored, healed); err != nil {
		return err
	}
	if s.Recorder == nil {
		return nil
	}
	full, err := s.GetRun(ctx, projectID, runID)
	if err != nil {
		return err
	}
	testRunID, err := s.Recorder.RecordRun(ctx, full)
	if err != nil {
		return err
	}
	if testRunID != "" {
		_, err = q.Exec(ctx, `UPDATE auto_runs SET test_run_id = $2 WHERE id = $1`, runID, testRunID)
	}
	return err
}
