package triage

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/pg"
)

// ---- Failure embeddings store (QĐ-20, migration 0053) ----------------------
//
// One vector per failed result and model. Every read and write is bound to
// a project; the table exists only where Postgres has pgvector.

// ErrNoVectors: this database has no failure_embeddings table (no pgvector).
var ErrNoVectors = errors.New("triage: failure embeddings need pgvector (migration 0053 found no extension)")

// Neighbor is a stored failure close to a query vector.
type Neighbor struct {
	ResultID string  `json:"resultId"`
	Distance float64 `json:"distance"` // cosine distance: 0 same direction, 2 opposite
}

// EmbeddingsAvailable reports whether the table exists here.
func (s *service) EmbeddingsAvailable(ctx context.Context) (bool, error) {
	var ok bool
	err := s.db.Q(ctx).QueryRow(ctx, `SELECT to_regclass('failure_embeddings') IS NOT NULL`).Scan(&ok)
	return ok, err
}

func vectorLiteral(v []float32) (string, error) {
	if len(v) == 0 || len(v) > 4096 {
		return "", fmt.Errorf("%w: vector of %d dimensions", ErrInvalid, len(v))
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return "", fmt.Errorf("%w: non-finite vector value", ErrInvalid)
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String(), nil
}

// SaveEmbedding stores (or replaces) a result's vector for a model.
func (s *service) SaveEmbedding(ctx context.Context, projectID, resultID, model string, doc FailureDocument, vec []float32) error {
	if !isUUID(projectID) || !isUUID(resultID) {
		return ErrNotFound
	}
	if model == "" || len(model) > 200 || len(doc.SHA256) != 64 {
		return fmt.Errorf("%w: model or document hash", ErrInvalid)
	}
	lit, err := vectorLiteral(vec)
	if err != nil {
		return err
	}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil {
		return err
	} else if !ok {
		return ErrNoVectors
	}
	_, err = s.db.Q(ctx).Exec(ctx, `
		INSERT INTO failure_embeddings (project_id, test_result_id, model, dim, doc_sha256, embedding, doc_tsv, doc_text)
		VALUES ($1, $2, $3, $4, $5, $6::public.vector, to_tsvector('simple', $7), $7)
		ON CONFLICT (project_id, test_result_id, model) DO UPDATE
		   SET dim = EXCLUDED.dim, doc_sha256 = EXCLUDED.doc_sha256, embedding = EXCLUDED.embedding,
		       doc_tsv = EXCLUDED.doc_tsv, doc_text = EXCLUDED.doc_text, created_at = now()`,
		projectID, resultID, model, len(vec), doc.SHA256, lit, doc.Text)
	return err
}

// EmbeddedDocument returns the hash stored for a result and model ("" when
// none), so an unchanged document is not embedded again.
func (s *service) EmbeddedDocument(ctx context.Context, projectID, resultID, model string) (string, error) {
	if !isUUID(projectID) || !isUUID(resultID) {
		return "", ErrNotFound
	}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil || !ok {
		return "", err
	}
	var sum string
	err := s.db.Q(ctx).QueryRow(ctx, `SELECT doc_sha256 FROM failure_embeddings WHERE project_id = $1 AND test_result_id = $2 AND model = $3`,
		projectID, resultID, model).Scan(&sum)
	if errors.Is(err, pg.ErrNoRows) {
		return "", nil
	}
	return sum, err
}

// NearestFailures returns up to limit other results of the project closest
// to vec under the same model, nearest first.
func (s *service) NearestFailures(ctx context.Context, projectID, excludeResultID, model string, vec []float32, limit int) ([]Neighbor, error) {
	if !isUUID(projectID) || (excludeResultID != "" && !isUUID(excludeResultID)) {
		return nil, ErrNotFound
	}
	if limit < 1 || limit > 50 {
		return nil, fmt.Errorf("%w: limit 1 to 50", ErrInvalid)
	}
	lit, err := vectorLiteral(vec)
	if err != nil {
		return nil, err
	}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNoVectors
	}
	if excludeResultID == "" {
		excludeResultID = "00000000-0000-0000-0000-000000000000"
	}
	rows, err := s.db.Q(ctx).Query(ctx, `
		SELECT test_result_id::text, embedding OPERATOR(public.<=>) $4::public.vector AS d
		  FROM failure_embeddings
		 WHERE project_id = $1 AND model = $2 AND dim = $3 AND test_result_id <> $5
		 ORDER BY d, test_result_id
		 LIMIT $6`, projectID, model, len(vec), lit, excludeResultID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Neighbor{}
	for rows.Next() {
		var n Neighbor
		if err := rows.Scan(&n.ResultID, &n.Distance); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ---- Hybrid retrieval (QĐ-20 week 6, migration 0054) ------------------------

// HybridNeighbor is a candidate from either half of the search.
type HybridNeighbor struct {
	ResultID   string  `json:"resultId"`
	Distance   float64 `json:"distance"`   // cosine, computed for every candidate
	VectorRank int     `json:"vectorRank"` // 1-based; 0 = not in the vector list
	TextRank   int     `json:"textRank"`   // 1-based; 0 = no shared word
	RRF        float64 `json:"rrf"`        // Σ 1/(rrfK + rank) over the lists it is in
	Text       string  `json:"-"`          // the stored document (0055), for reranking
}

// rrfK is reciprocal rank fusion's constant (Cormack et al. use 60).
const rrfK = 60

var lexemeOK = regexp.MustCompile(`^[a-z0-9_.-]{2,64}$`)

// textQuery turns a document into an OR of its words, as the same parser
// indexed them; "" when nothing usable is left.
func (s *service) textQuery(ctx context.Context, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	rows, err := s.db.Q(ctx).Query(ctx, `SELECT unnest(tsvector_to_array(to_tsvector('simple', $1)))`, text)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var terms []string
	for rows.Next() && len(terms) < 64 {
		var l string
		if err := rows.Scan(&l); err != nil {
			return "", err
		}
		if lexemeOK.MatchString(l) {
			terms = append(terms, "'"+l+"'")
		}
	}
	return strings.Join(terms, " | "), rows.Err()
}

// HybridFailures returns up to limit other results of the project, fused
// from the limit nearest vectors and the limit best full-text matches of
// text, best fused score first.
func (s *service) HybridFailures(ctx context.Context, projectID, excludeResultID, model string, vec []float32, text string, limit int) ([]HybridNeighbor, error) {
	if !isUUID(projectID) || (excludeResultID != "" && !isUUID(excludeResultID)) {
		return nil, ErrNotFound
	}
	if limit < 1 || limit > 50 {
		return nil, fmt.Errorf("%w: limit 1 to 50", ErrInvalid)
	}
	lit, err := vectorLiteral(vec)
	if err != nil {
		return nil, err
	}
	if ok, err := s.EmbeddingsAvailable(ctx); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNoVectors
	}
	q, err := s.textQuery(ctx, text)
	if err != nil {
		return nil, err
	}
	if excludeResultID == "" {
		excludeResultID = "00000000-0000-0000-0000-000000000000"
	}
	rows, err := s.db.Q(ctx).Query(ctx, `
		WITH v AS (
		     SELECT test_result_id, row_number() OVER (ORDER BY embedding OPERATOR(public.<=>) $4::public.vector, test_result_id) AS r
		       FROM failure_embeddings
		      WHERE project_id = $1 AND model = $2 AND dim = $3 AND test_result_id <> $5
		      ORDER BY embedding OPERATOR(public.<=>) $4::public.vector, test_result_id
		      LIMIT $6),
		     t AS (
		     SELECT f.test_result_id, row_number() OVER (ORDER BY ts_rank_cd(f.doc_tsv, to_tsquery('simple', $7)) DESC, f.test_result_id) AS r
		       FROM failure_embeddings f
		      WHERE $7 <> '' AND f.project_id = $1 AND f.model = $2 AND f.dim = $3 AND f.test_result_id <> $5
		        AND f.doc_tsv @@ to_tsquery('simple', $7)
		      ORDER BY ts_rank_cd(f.doc_tsv, to_tsquery('simple', $7)) DESC, f.test_result_id
		      LIMIT $6),
		     fused AS (
		     SELECT test_result_id, coalesce(v.r, 0) AS vr, coalesce(t.r, 0) AS tr,
		            coalesce(1.0 / ($8 + v.r), 0) + coalesce(1.0 / ($8 + t.r), 0) AS rrf
		       FROM v FULL JOIN t USING (test_result_id))
		SELECT fused.test_result_id::text, f.embedding OPERATOR(public.<=>) $4::public.vector, fused.vr, fused.tr, fused.rrf, f.doc_text
		  FROM fused
		  JOIN failure_embeddings f ON f.project_id = $1 AND f.test_result_id = fused.test_result_id AND f.model = $2
		 ORDER BY fused.rrf DESC, fused.test_result_id
		 LIMIT $6`, projectID, model, len(vec), lit, excludeResultID, limit, q, rrfK)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HybridNeighbor{}
	for rows.Next() {
		var n HybridNeighbor
		if err := rows.Scan(&n.ResultID, &n.Distance, &n.VectorRank, &n.TextRank, &n.RRF, &n.Text); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
