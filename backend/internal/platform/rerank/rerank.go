// Package rerank scores (query, text) pairs with a cross-encoder through
// Hugging Face Text Embeddings Inference's /rerank (QĐ-20 week 7): the
// server's own `tei` service in compose. The operator sets the endpoint
// (RERANK_URL); HTTP goes through platform/outbound, bound to that host.
package rerank

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/vinh/automation-testing-platform/backend/internal/platform/outbound"
)

const (
	// MaxTexts bounds one request (an investigation reranks at most 20).
	MaxTexts = 64
	// MaxText bounds one text in bytes, like embed.MaxText.
	MaxText = 8 << 10
)

var (
	// ErrInput: no query, no texts, too many, or one too long.
	ErrInput = errors.New("rerank: invalid input")
	// ErrAnswer: not one finite score in [0, 1] per text.
	ErrAnswer = errors.New("rerank: unexpected answer")
)

// Client reranks at one endpoint.
type Client struct {
	url  string
	http *outbound.Client
}

// New returns a client for baseURL (the service root, e.g. http://tei:80).
func New(baseURL string) (*Client, error) {
	baseURL = strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	h, err := outbound.New(time.Minute, baseURL)
	if err != nil {
		return nil, fmt.Errorf("rerank: RERANK_URL: %w", err)
	}
	return &Client{url: baseURL + "/rerank", http: h}, nil
}

// Rerank returns one relevance score per text, in the texts' order: the
// model's probability that the text answers the query (0 to 1).
func (c *Client) Rerank(ctx context.Context, query string, texts []string) ([]float64, error) {
	if strings.TrimSpace(query) == "" || len(query) > MaxText || len(texts) == 0 || len(texts) > MaxTexts {
		return nil, fmt.Errorf("%w: query and 1 to %d texts", ErrInput, MaxTexts)
	}
	for i, t := range texts {
		if strings.TrimSpace(t) == "" || len(t) > MaxText {
			return nil, fmt.Errorf("%w: text %d is empty or over %d bytes", ErrInput, i, MaxText)
		}
	}
	var out []struct {
		Index int     `json:"index"`
		Score float64 `json:"score"`
	}
	// raw_scores false: TEI applies the sigmoid, so scores are comparable
	// across queries and a threshold means the same thing everywhere.
	if err := c.http.PostJSON(ctx, c.url, map[string]any{"query": query, "texts": texts, "raw_scores": false, "truncate": true}, &out); err != nil {
		return nil, fmt.Errorf("rerank: %w", err)
	}
	if len(out) != len(texts) {
		return nil, fmt.Errorf("%w: %d scores for %d texts", ErrAnswer, len(out), len(texts))
	}
	scores := make([]float64, len(texts))
	seen := make([]bool, len(texts))
	for _, s := range out {
		if s.Index < 0 || s.Index >= len(texts) || seen[s.Index] || math.IsNaN(s.Score) || s.Score < 0 || s.Score > 1 {
			return nil, fmt.Errorf("%w: index %d, score %v", ErrAnswer, s.Index, s.Score)
		}
		seen[s.Index] = true
		scores[s.Index] = s.Score
	}
	return scores, nil
}
