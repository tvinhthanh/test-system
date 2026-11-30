package triage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/pg/pgtest"
	"github.com/vinh/automation-testing-platform/backend/internal/results"
	"github.com/vinh/automation-testing-platform/backend/internal/triage"
	"github.com/vinh/automation-testing-platform/backend/migrations"
)

// Needs a Postgres with pgvector (CI builds deploy/postgres); skips on one
// without it, where migration 0053 creates no table.
func TestFailureEmbeddingsAgainstPostgres(t *testing.T) {
	db := pgtest.New(t, migrations.FS)
	ctx := context.Background()
	svc := triage.New(db, results.New(db))
	ok, err := svc.EmbeddingsAvailable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		if err := svc.SaveEmbedding(ctx, pA, r1, "m", triage.FailureDocument{SHA256: sha('a')}, []float32{1}); !errors.Is(err, triage.ErrNoVectors) {
			t.Errorf("without pgvector: err = %v, want ErrNoVectors", err)
		}
		if err := svc.PurgeProject(ctx, pA); err != nil {
			t.Errorf("purge without pgvector: %v", err)
		}
		t.Skip("this Postgres has no pgvector; failure_embeddings not created (migration 0053)")
	}

	doc := triage.FailureDocument{SHA256: sha('a')}
	save := func(project, result, model string, v ...float32) {
		t.Helper()
		if err := svc.SaveEmbedding(ctx, project, result, model, doc, v); err != nil {
			t.Fatalf("save %s/%s: %v", project, result, err)
		}
	}
	save(pA, r1, "bge-m3", 1, 0, 0)
	save(pA, r2, "bge-m3", 0.9, 0.1, 0)
	save(pA, r3, "bge-m3", 0, 1, 0)
	save(pA, r4, "other", 1, 0, 0)  // another model: never compared
	save(pA, r5, "bge-m3", 1, 0)    // another dimension: never compared
	save(pB, r6, "bge-m3", 1, 0, 0) // another project: never seen

	got, err := svc.NearestFailures(ctx, pA, r1, "bge-m3", []float32{1, 0, 0}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ResultID != r2 || got[1].ResultID != r3 || got[0].Distance >= got[1].Distance {
		t.Fatalf("nearest = %+v, want r2 then r3 only", got)
	}
	if got[1].Distance < 0.99 || got[1].Distance > 1.01 {
		t.Errorf("orthogonal distance = %v, want 1", got[1].Distance)
	}

	// Replacing keeps one row and the new hash.
	doc = triage.FailureDocument{SHA256: sha('b')}
	save(pA, r1, "bge-m3", 0, 0, 1)
	if h, err := svc.EmbeddedDocument(ctx, pA, r1, "bge-m3"); err != nil || h != sha('b') {
		t.Errorf("hash after replace = %q, %v", h, err)
	}
	if h, err := svc.EmbeddedDocument(ctx, pA, r1, "never"); err != nil || h != "" {
		t.Errorf("hash for an unknown model = %q, %v", h, err)
	}

	// Purges remove vectors with the project and with the results.
	if err := svc.PurgeResults(ctx, []string{r2}); err != nil {
		t.Fatal(err)
	}
	got, _ = svc.NearestFailures(ctx, pA, "", "bge-m3", []float32{1, 0, 0}, 10)
	for _, n := range got {
		if n.ResultID == r2 {
			t.Error("PurgeResults left the result's vector")
		}
	}
	if err := svc.PurgeProject(ctx, pA); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.NearestFailures(ctx, pA, "", "bge-m3", []float32{1, 0, 0}, 10); len(got) != 0 {
		t.Errorf("PurgeProject left %d vectors", len(got))
	}
	if got, _ := svc.NearestFailures(ctx, pB, "", "bge-m3", []float32{1, 0, 0}, 10); len(got) != 1 {
		t.Errorf("purging project A touched project B: %+v", got)
	}

	// Bad input never reaches SQL.
	for name, err := range map[string]error{
		"zero dims": svc.SaveEmbedding(ctx, pA, r1, "m", doc, nil),
		"bad hash":  svc.SaveEmbedding(ctx, pA, r1, "m", triage.FailureDocument{SHA256: "x"}, []float32{1}),
		"bad id":    svc.SaveEmbedding(ctx, "nope", r1, "m", doc, []float32{1}),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

const (
	pA = "11111111-1111-4111-8111-111111111111"
	pB = "22222222-2222-4222-8222-222222222222"
	r1 = "a0000000-0000-4000-8000-000000000001"
	r2 = "a0000000-0000-4000-8000-000000000002"
	r3 = "a0000000-0000-4000-8000-000000000003"
	r4 = "a0000000-0000-4000-8000-000000000004"
	r5 = "a0000000-0000-4000-8000-000000000005"
	r6 = "a0000000-0000-4000-8000-000000000006"
)

func sha(c byte) string {
	b := make([]byte, 64)
	for i := range b {
		b[i] = c
	}
	return string(b)
}
