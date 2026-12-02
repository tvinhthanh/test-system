package triage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/pg/pgtest"
	"github.com/vinh/automation-testing-platform/backend/migrations"
)

func withSemanticJSON(t *testing.T, raw json.RawMessage, sem []SemanticFailure, similar []map[string]any) json.RawMessage {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m["semanticFailures"] = sem
	if similar != nil {
		m["similarFailures"] = similar
	}
	b, _ := json.Marshal(m)
	return b
}

// The rules use failures close in meaning only when people decided them
// strongly enough, and never over an identical error explained before.
func TestRulesUseSemanticFailures(t *testing.T) {
	when := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	// An assertion: alone, the rules say app_bug at 0.45.
	assertion := evidenceJSON(t, "Error: expect(locator).toHaveCount(expected) failed Expected: 0 Received: 3", "staging", nil, nil)
	confirmed := SemanticFailure{Category: CategoryEnvData, Label: "confirmed", Failures: 1, Similarity: 0.91, LastAt: when}

	v, err := investigateByRules(withSemanticJSON(t, assertion, []SemanticFailure{confirmed}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if v.Category != CategoryEnvData || v.Confidence < 0.7 {
		t.Fatalf("confirmed neighbour: %s %.2f, want env_data ≥ 0.7", v.Category, v.Confidence)
	}
	found := false
	for _, f := range v.Evidence {
		found = found || (f.Source == "similar_failures" && strings.Contains(f.Fact, "similar meaning") && strings.Contains(f.Fact, "resolved"))
	}
	if !found {
		t.Errorf("no similar_failures fact: %+v", v.Evidence)
	}

	for name, sem := range map[string]SemanticFailure{
		"below the similarity threshold": {Category: CategoryEnvData, Label: "confirmed", Failures: 3, Similarity: 0.84, LastAt: when},
		"a single accepted decision":     {Category: CategoryEnvData, Label: "accepted", Failures: 1, Similarity: 0.95, LastAt: when},
		"an invalid category":            {Category: "cosmic_rays", Label: "confirmed", Failures: 2, Similarity: 0.95, LastAt: when},
	} {
		v, _ := investigateByRules(withSemanticJSON(t, assertion, []SemanticFailure{sem}, nil))
		if v.Category == CategoryEnvData || v.Category == "cosmic_rays" {
			t.Errorf("%s: used anyway (%s %.2f)", name, v.Category, v.Confidence)
		}
	}
	two := SemanticFailure{Category: CategoryEnvData, Label: "accepted", Failures: 2, Similarity: 0.88, LastAt: when}
	if v, _ := investigateByRules(withSemanticJSON(t, assertion, []SemanticFailure{two}, nil)); v.Category != CategoryEnvData {
		t.Errorf("two accepted neighbours: %s, want env_data", v.Category)
	}

	// An identical error explained for another test is the stronger signal.
	exact := []map[string]any{{"category": "test_bug", "tests": 1, "example": "cart › starts empty", "lastAcceptedAt": when}}
	if v, _ := investigateByRules(withSemanticJSON(t, assertion, []SemanticFailure{confirmed}, exact)); v.Category != CategoryTestBug {
		t.Errorf("exact match must win: %s", v.Category)
	}
	// Without embeddings, the rules are unchanged (E01 stays comparable).
	if a, b := mustRules(t, assertion), mustRules(t, withSemanticJSON(t, assertion, nil, nil)); a.Category != b.Category || a.Confidence != b.Confidence {
		t.Errorf("empty semanticFailures changed the verdict: %v vs %v", a, b)
	}
}

func mustRules(t *testing.T, raw json.RawMessage) ruleVerdict {
	t.Helper()
	v, err := investigateByRules(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestComposeEvidence(t *testing.T) {
	all := map[string]json.RawMessage{"similarFailures": json.RawMessage(`[{"category":"test_bug"}]`)}
	composeEvidence(all)
	var got map[string][]map[string]any
	if err := json.Unmarshal(all["similar"], &got); err != nil {
		t.Fatal(err)
	}
	if len(got["sameError"]) != 1 || got["similarMeaning"] == nil || len(got["similarMeaning"]) != 0 {
		t.Errorf("similar = %s", all["similar"])
	}
}

// fakeEmbedder maps a document to a vector by a keyword, so the test
// controls which failures are close.
type fakeEmbedder struct{ calls int }

func (f *fakeEmbedder) Model() string { return "fake-embed" }
func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.calls++
	out := make([][]float32, len(texts))
	for i, t := range texts {
		switch {
		case strings.Contains(t, "cart"):
			out[i] = []float32{1, 0.05, 0}
		case strings.Contains(t, "basket"):
			out[i] = []float32{0.98, 0.1, 0}
		default:
			out[i] = []float32{0, 0, 1}
		}
	}
	return out, nil
}

type rerankFunc func(ctx context.Context, query string, texts []string) ([]float64, error)

func (f rerankFunc) Rerank(ctx context.Context, query string, texts []string) ([]float64, error) {
	return f(ctx, query, texts)
}

type fakeSource struct{ items []PendingFailure }

func (f *fakeSource) FailuresAwaitingEmbedding(_ context.Context, model string, _ time.Duration, limit int) ([]PendingFailure, error) {
	if len(f.items) > limit {
		return f.items[:limit], nil
	}
	return f.items, nil
}

func failureEvidence(msg string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"failureContext": map[string]any{
		"result": map[string]any{"displayName": "t", "finalStatus": "failed"}, "attempts": []map[string]any{{"status": "failed", "message": msg}},
	}})
	return b
}

// Needs pgvector (CI); skips without it.
func TestSemanticFailuresAgainstPostgres(t *testing.T) {
	db := pgtest.New(t, migrations.FS)
	ctx := context.Background()
	emb := &fakeEmbedder{}
	s := &service{db: db, now: time.Now, embed: emb}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil || !ok {
		t.Skipf("no pgvector here (%v)", err)
	}
	const (
		project = "33333333-3333-4333-8333-333333333333"
		other   = "44444444-4444-4444-8444-444444444444"
		run     = "55555555-5555-4555-8555-555555555555"
		current = "c0000000-0000-4000-8000-000000000001"
		cartA   = "c0000000-0000-4000-8000-000000000002"
		cartB   = "c0000000-0000-4000-8000-000000000003"
		far     = "c0000000-0000-4000-8000-000000000004"
		undec   = "c0000000-0000-4000-8000-000000000005"
		foreign = "c0000000-0000-4000-8000-000000000006"
	)
	src := &fakeSource{items: []PendingFailure{
		{project, cartA, failureEvidence("cart has 3 items, want 0")},
		{project, cartB, failureEvidence("basket not empty after login")},
		{project, far, failureEvidence("certificate expired")},
		{project, undec, failureEvidence("cart still shows items")},
		{other, foreign, failureEvidence("cart has items")},
	}}
	if n, err := s.EmbedPending(ctx, src, 10); err != nil || n != 5 {
		t.Fatalf("EmbedPending = %d, %v", n, err)
	}
	// Decisions: cartA resolved as env_data (confirmed), cartB accepted as
	// env_data through its hypothesis, far confirmed as env_infra, undec none,
	// and the other project's failure decided too — it must never show.
	var hyp string
	if err := db.Q(ctx).QueryRow(ctx, `INSERT INTO ai_hypotheses (project_id, test_result_id, category, confidence, model, prompt_version) VALUES ($1, $2, 'env_data', 0.6, 'm', 'v') RETURNING id`, project, cartB).Scan(&hyp); err != nil {
		t.Fatal(err)
	}
	for _, e := range []struct {
		project, result, typ, payload string
		hyp                           any
	}{
		{project, cartA, "RESOLVED", `{"category":"env_data"}`, nil},
		{project, cartB, "HYPOTHESIS_ACCEPTED", `{}`, hyp},
		{project, far, "RESOLVED", `{"category":"env_infra"}`, nil},
		{other, foreign, "RESOLVED", `{"category":"app_bug"}`, nil},
	} {
		if _, err := db.Q(ctx).Exec(ctx, `INSERT INTO triage_events (project_id, test_result_id, run_id, type, actor_type, actor_id, hypothesis_id, payload) VALUES ($1, $2, $3, $4, 'USER', 'u', $5, $6)`,
			e.project, e.result, run, e.typ, e.hyp, e.payload); err != nil {
			t.Fatal(err)
		}
	}

	calls := emb.calls
	got := s.semanticFailures(ctx, project, current, failureEvidence("cart shows 2 items, want 0"))
	if emb.calls != calls+1 {
		t.Errorf("the current failure had no vector: want one embed call, got %d", emb.calls-calls)
	}
	if len(got) != 1 || got[0].Category != CategoryEnvData || got[0].Label != "confirmed" || got[0].Failures != 2 || got[0].Similarity < 0.99 {
		t.Fatalf("semantic failures = %+v, want one env_data group of 2, confirmed", got)
	}
	// Its vector is stored now: a second look embeds nothing.
	calls = emb.calls
	_ = s.semanticFailures(ctx, project, current, failureEvidence("cart shows 2 items, want 0"))
	if emb.calls != calls {
		t.Error("the stored vector was not reused")
	}
	// Nothing to embed twice.
	if n, err := s.EmbedPending(ctx, &fakeSource{}, 10); err != nil || n != 0 {
		t.Errorf("empty source: %d, %v", n, err)
	}
	// With a reranker (week 7) it decides instead of the cosine: the far
	// certificate failure it scores high comes in, the cart ones it scores
	// low go. A reranker that fails leaves the cosine rules in charge.
	s.rerank = rerankFunc(func(_ context.Context, _ string, texts []string) ([]float64, error) {
		out := make([]float64, len(texts))
		for i, t := range texts {
			if strings.Contains(t, "certificate") {
				out[i] = 0.93
			} else {
				out[i] = 0.1
			}
		}
		return out, nil
	})
	got = s.semanticFailures(ctx, project, current, failureEvidence("cart shows 2 items, want 0"))
	if len(got) != 1 || got[0].Category != CategoryEnvInfra || got[0].Rerank != 0.93 {
		t.Fatalf("with a reranker: %+v, want only env_infra at 0.93", got)
	}
	s.rerank = rerankFunc(func(context.Context, string, []string) ([]float64, error) { return nil, context.DeadlineExceeded })
	got = s.semanticFailures(ctx, project, current, failureEvidence("cart shows 2 items, want 0"))
	if len(got) != 1 || got[0].Category != CategoryEnvData || got[0].Rerank != 0 {
		t.Fatalf("with a failing reranker: %+v, want the cosine result back", got)
	}
	s.rerank = nil

	// Without an embedder: no semantic evidence, evidence unchanged.
	s.embed = nil
	raw := failureEvidence("x")
	if out := s.withSemantic(ctx, project, current, raw); string(out) != string(raw) {
		t.Error("withSemantic changed the evidence without an embedder")
	}
}
