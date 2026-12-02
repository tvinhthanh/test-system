package triage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/pg"
)

// ---- Similar failures by meaning (QĐ-20, ADR-002 §2.3, §2.5) ---------------
//
// The worker embeds failed results in the background (EmbedPending); an
// investigation then looks up the failures of the same project whose
// documents are closest to this one and keeps only those a person decided,
// grouped by the category decided. Without an embedder or pgvector nothing
// here runs and investigations behave exactly as before.

// Embedder turns failure documents into vectors (platform/embed.Client).
type Embedder interface {
	Model() string
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// FailureSource lists failed results without a vector (query.FailuresAwaitingEmbedding).
type FailureSource interface {
	FailuresAwaitingEmbedding(ctx context.Context, model string, since time.Duration, limit int) ([]PendingFailure, error)
}

// PendingFailure is one failed result to embed: evidence shaped like
// query.InvestigationEvidence's failureContext.
type PendingFailure struct {
	ProjectID string
	ResultID  string
	Evidence  json.RawMessage
}

// Reranker scores (query, text) pairs with a cross-encoder
// (platform/rerank.Client, week 7): 0 to 1, higher is closer.
type Reranker interface {
	Rerank(ctx context.Context, query string, texts []string) ([]float64, error)
}

// WithReranker turns on reranking of the closest failures (RERANK_URL).
func WithReranker(r Reranker) Option {
	return func(s *service) { s.rerank = r }
}

// WithEmbeddings turns on embedding (EMBED=on).
func WithEmbeddings(e Embedder) Option {
	return func(s *service) { s.embed = e }
}

const (
	// EmbedWindow: failures older than this are not embedded by the sweep.
	EmbedWindow = 30 * 24 * time.Hour
	// semanticFetch neighbours are read; those under semanticMinSimilarity
	// are dropped before anyone sees them.
	semanticFetch         = 20
	semanticMinSimilarity = 0.80
	// A full-text hit (week 6: same selector, same error code) is kept at a
	// lower cosine when it ranks among the first few on words.
	semanticTextTop           = 5
	semanticTextMinSimilarity = 0.60
	// With a reranker, a candidate it scores at least this stays whatever
	// its cosine; one it scores lower goes (a cross-encoder reads both
	// documents, a cosine only compares their summaries). Uncalibrated, like
	// the cosine thresholds: retrieval-v0 on the server is the first measure.
	semanticRerankMin = 0.5
	// The rules act on a group only from this similarity (ADR-002 §2.3: the
	// threshold is to be calibrated on the evaluation set once real
	// confirmed failures exist — until then deliberately strict).
	semanticRuleSimilarity = 0.85
)

// EmbedPending embeds up to limit failed results that have no vector for
// the embedder's model. It returns how many it stored.
func (s *service) EmbedPending(ctx context.Context, src FailureSource, limit int) (int, error) {
	if s.embed == nil || src == nil {
		return 0, nil
	}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil || !ok {
		if err == nil {
			err = ErrNoVectors
		}
		return 0, err
	}
	items, err := src.FailuresAwaitingEmbedding(ctx, s.embed.Model(), EmbedWindow, limit)
	if err != nil || len(items) == 0 {
		return 0, err
	}
	docs := make([]FailureDocument, 0, len(items))
	keep := items[:0]
	for _, it := range items {
		d, err := BuildFailureDocument(it.Evidence)
		if err != nil {
			continue
		}
		docs = append(docs, d)
		keep = append(keep, it)
	}
	if len(docs) == 0 {
		return 0, nil
	}
	texts := make([]string, len(docs))
	for i, d := range docs {
		texts[i] = d.Text
	}
	vecs, err := s.embed.Embed(ctx, texts)
	if err != nil {
		return 0, err
	}
	n := 0
	for i, it := range keep {
		if err := s.SaveEmbedding(ctx, it.ProjectID, it.ResultID, s.embed.Model(), docs[i], vecs[i]); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// SemanticFailure is one category the team decided for failures close in
// meaning to this one.
type SemanticFailure struct {
	Category Category `json:"category"`
	// Label is the strongest decision behind it: confirmed (RESOLVED with a
	// category), accepted (HYPOTHESIS_ACCEPTED), marked (MARKED_FLAKY /
	// MARKED_KNOWN_ISSUE). Accepted is not proof of the cause (§2.5).
	Label      string    `json:"label"`
	Failures   int       `json:"failures"`
	Similarity float64   `json:"similarity"`       // best cosine, 1 = same direction
	Rerank     float64   `json:"rerank,omitempty"` // best cross-encoder score, with a reranker
	LastAt     time.Time `json:"lastDecidedAt"`
}

var labelRank = map[string]int{"confirmed": 3, "accepted": 2, "marked": 1}

func (s *service) storedVector(ctx context.Context, projectID, resultID string) ([]float32, error) {
	var text string
	err := s.db.Q(ctx).QueryRow(ctx, `SELECT embedding::text FROM failure_embeddings WHERE project_id = $1 AND test_result_id = $2 AND model = $3`,
		projectID, resultID, s.embed.Model()).Scan(&text)
	if errors.Is(err, pg.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.Trim(text, "[]"), ",")
	v := make([]float32, len(parts))
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return nil, fmt.Errorf("triage: stored vector: %w", err)
		}
		v[i] = float32(f)
	}
	return v, nil
}

// semanticFailures returns, for one failed result, the categories decided
// for failures of the same project closest in meaning. Nil without an
// embedder, without pgvector, or when the endpoint cannot be reached: the
// investigation then goes on with the other evidence.
func (s *service) semanticFailures(ctx context.Context, projectID, resultID string, raw json.RawMessage) []SemanticFailure {
	if s.embed == nil {
		return nil
	}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil || !ok {
		return nil
	}
	doc, err := BuildFailureDocument(raw)
	if err != nil {
		return nil
	}
	vec, err := s.storedVector(ctx, projectID, resultID)
	if err != nil {
		return nil
	}
	if vec == nil {
		vecs, err := s.embed.Embed(ctx, []string{doc.Text})
		if err != nil || len(vecs) != 1 {
			return nil
		}
		vec = vecs[0]
		_ = s.SaveEmbedding(ctx, projectID, resultID, s.embed.Model(), doc, vec)
	}
	near, err := s.HybridFailures(ctx, projectID, resultID, s.embed.Model(), vec, doc.Text, semanticFetch)
	if err != nil || len(near) == 0 {
		return nil
	}
	reranked := s.rerankScores(ctx, doc.Text, near)
	sim := map[string]float64{}
	ids := make([]string, 0, len(near))
	for _, n := range near {
		cos := 1 - n.Distance
		keep := cos >= semanticMinSimilarity || (n.TextRank >= 1 && n.TextRank <= semanticTextTop && cos >= semanticTextMinSimilarity)
		if r, ok := reranked[n.ResultID]; ok {
			keep = r >= semanticRerankMin
		}
		if keep {
			sim[n.ResultID] = 1 - n.Distance
			ids = append(ids, n.ResultID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// The latest decisive event of each neighbour, with its category from the
	// event or, for an accepted hypothesis, from the hypothesis.
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT DISTINCT ON (e.test_result_id)
		       e.test_result_id::text, e.type,
		       coalesce(e.payload->>'category', h.category, CASE WHEN e.type = 'MARKED_FLAKY' THEN 'flaky_timing' END),
		       e.occurred_at
		  FROM triage_events e
		  LEFT JOIN ai_hypotheses h ON h.id = e.hypothesis_id AND h.project_id = e.project_id
		 WHERE e.project_id = $1 AND e.test_result_id::text = ANY($2)
		   AND e.type IN ('RESOLVED', 'HYPOTHESIS_ACCEPTED', 'MARKED_FLAKY', 'MARKED_KNOWN_ISSUE')
		 ORDER BY e.test_result_id, e.occurred_at DESC`, projectID, ids)
	if err != nil {
		return nil
	}
	defer rows.Close()
	groups := map[Category]*SemanticFailure{}
	for rows.Next() {
		var id, typ string
		var cat *string
		var at time.Time
		if rows.Scan(&id, &typ, &cat, &at) != nil || cat == nil || !ValidCategory(Category(*cat)) {
			continue
		}
		label := map[string]string{"RESOLVED": "confirmed", "HYPOTHESIS_ACCEPTED": "accepted", "MARKED_FLAKY": "marked", "MARKED_KNOWN_ISSUE": "marked"}[typ]
		g := groups[Category(*cat)]
		if g == nil {
			g = &SemanticFailure{Category: Category(*cat), Label: label}
			groups[Category(*cat)] = g
		}
		g.Failures++
		if sim[id] > g.Similarity {
			g.Similarity = sim[id]
		}
		if r := reranked[id]; r > g.Rerank {
			g.Rerank = float64(int(r*1000+0.5)) / 1000
		}
		if labelRank[label] > labelRank[g.Label] {
			g.Label = label
		}
		if at.After(g.LastAt) {
			g.LastAt = at.UTC()
		}
	}
	out := make([]SemanticFailure, 0, len(groups))
	for _, g := range groups {
		g.Similarity = float64(int(g.Similarity*1000+0.5)) / 1000
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if labelRank[out[i].Label] != labelRank[out[j].Label] {
			return labelRank[out[i].Label] > labelRank[out[j].Label]
		}
		if out[i].Similarity != out[j].Similarity {
			return out[i].Similarity > out[j].Similarity
		}
		return out[i].Category < out[j].Category
	})
	return out
}

// rerankScores scores the candidates that have a stored document with the
// cross-encoder; empty without a reranker or when it fails (the cosine rules
// then decide, as before week 7).
func (s *service) rerankScores(ctx context.Context, query string, near []HybridNeighbor) map[string]float64 {
	out := map[string]float64{}
	if s.rerank == nil {
		return out
	}
	var ids, texts []string
	for _, n := range near {
		if strings.TrimSpace(n.Text) != "" {
			ids = append(ids, n.ResultID)
			texts = append(texts, n.Text)
		}
	}
	if len(texts) == 0 {
		return out
	}
	scores, err := s.rerank.Rerank(ctx, query, texts)
	if err != nil || len(scores) != len(ids) {
		return out
	}
	for i, id := range ids {
		out[id] = scores[i]
	}
	return out
}

// withSemantic adds "semanticFailures" to the evidence when there are any.
func (s *service) withSemantic(ctx context.Context, projectID, resultID string, raw json.RawMessage) json.RawMessage {
	sem := s.semanticFailures(ctx, projectID, resultID, raw)
	if len(sem) == 0 {
		return raw
	}
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return raw
	}
	b, err := json.Marshal(sem)
	if err != nil {
		return raw
	}
	all["semanticFailures"] = b
	out, err := json.Marshal(all)
	if err != nil {
		return raw
	}
	return out
}
