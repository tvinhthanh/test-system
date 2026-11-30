// Package embed turns text into vectors through an OpenAI-compatible
// /embeddings endpoint (QĐ-20, ADR-002 §2.1): the server's own Ollama in
// compose, or vLLM, Text Embeddings Inference, a company gateway. The
// operator sets the endpoint (EMBED_BASE_URL) and model (EMBED_MODEL);
// organizations never do. HTTP goes through platform/outbound, bound to
// that one host.
package embed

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
	// MaxBatch bounds one request: a backfill sends at most this many texts.
	MaxBatch = 64
	// MaxText bounds one text in bytes; callers build documents under it
	// (a failure document is ≤ 2 KB, ADR-002 §2.2).
	MaxText = 8 << 10
	// MaxDim is the largest vector accepted (and the column check's bound).
	MaxDim = 4096
)

var (
	// ErrInput: nothing to embed, too many texts, or a text over MaxText.
	ErrInput = errors.New("embed: invalid input")
	// ErrAnswer: the endpoint answered, but not with one finite vector of
	// one dimension per text.
	ErrAnswer = errors.New("embed: unexpected answer")
)

// Client embeds with one model at one endpoint.
type Client struct {
	url   string
	model string
	http  *outbound.Client
}

// New returns a client for baseURL (…/v1) and model.
func New(baseURL, model string) (*Client, error) {
	baseURL = strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, errors.New("embed: a model is required")
	}
	h, err := outbound.New(2*time.Minute, baseURL)
	if err != nil {
		return nil, fmt.Errorf("embed: EMBED_BASE_URL: %w", err)
	}
	// 64 texts × 4096 dimensions of JSON numbers is a few MB.
	return &Client{url: baseURL + "/embeddings", model: model, http: h.WithMaxBody(32 << 20)}, nil
}

// Model is the model name, stored next to every vector.
func (c *Client) Model() string { return c.model }

// Embed returns one vector per text, in order, all of one dimension.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 || len(texts) > MaxBatch {
		return nil, fmt.Errorf("%w: %d texts (1 to %d)", ErrInput, len(texts), MaxBatch)
	}
	for i, t := range texts {
		if strings.TrimSpace(t) == "" || len(t) > MaxText {
			return nil, fmt.Errorf("%w: text %d is empty or over %d bytes", ErrInput, i, MaxText)
		}
	}
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := c.http.PostJSON(ctx, c.url, map[string]any{"model": c.model, "input": texts}, &out); err != nil {
		return nil, fmt.Errorf("embed: %w", err)
	}
	if len(out.Data) != len(texts) {
		return nil, fmt.Errorf("%w: %d vectors for %d texts", ErrAnswer, len(out.Data), len(texts))
	}
	vecs := make([][]float32, len(texts))
	dim := 0
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(texts) || vecs[d.Index] != nil {
			return nil, fmt.Errorf("%w: index %d missing, repeated or out of range", ErrAnswer, d.Index)
		}
		if dim == 0 {
			dim = len(d.Embedding)
		}
		if len(d.Embedding) == 0 || len(d.Embedding) != dim || dim > MaxDim {
			return nil, fmt.Errorf("%w: vector of %d dimensions (want one size, 1 to %d)", ErrAnswer, len(d.Embedding), MaxDim)
		}
		v := make([]float32, dim)
		norm := 0.0
		for i, x := range d.Embedding {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil, fmt.Errorf("%w: a non-finite value", ErrAnswer)
			}
			v[i] = float32(x)
			norm += x * x
		}
		if norm == 0 {
			// A zero vector has no direction: cosine distance to it is undefined.
			return nil, fmt.Errorf("%w: a zero vector", ErrAnswer)
		}
		vecs[d.Index] = v
	}
	return vecs, nil
}
