package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func server(t *testing.T, answer func(model string, input []string) any) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer(req.Model, req.Input))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/v1/", "bge-m3")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type item struct {
	Index     int       `json:"index"`
	Embedding []float64 `json:"embedding"`
}

func TestEmbedOrdersByIndex(t *testing.T) {
	var gotModel string
	c := server(t, func(model string, input []string) any {
		gotModel = model
		// Answered out of order, as an endpoint may.
		data := []item{}
		for i := len(input) - 1; i >= 0; i-- {
			data = append(data, item{Index: i, Embedding: []float64{float64(i + 1), 0.5, -1}})
		}
		return map[string]any{"data": data}
	})
	vecs, err := c.Embed(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if gotModel != "bge-m3" || c.Model() != "bge-m3" {
		t.Errorf("model = %q", gotModel)
	}
	for i, v := range vecs {
		if len(v) != 3 || v[0] != float32(i+1) {
			t.Errorf("vector %d = %v", i, v)
		}
	}
}

func TestEmbedRefusesBadAnswers(t *testing.T) {
	cases := map[string][]item{
		"too few":         {{0, []float64{1}}},
		"mixed dims":      {{0, []float64{1, 2}}, {1, []float64{1}}},
		"repeated index":  {{0, []float64{1}}, {0, []float64{1}}},
		"index too large": {{0, []float64{1}}, {5, []float64{1}}},
		"zero vector":     {{0, []float64{0, 0}}, {1, []float64{1, 0}}},
		"empty vector":    {{0, []float64{}}, {1, []float64{}}},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			c := server(t, func(string, []string) any { return map[string]any{"data": data} })
			if _, err := c.Embed(context.Background(), []string{"a", "b"}); !errors.Is(err, ErrAnswer) {
				t.Errorf("err = %v, want ErrAnswer", err)
			}
		})
	}
}

func TestEmbedRefusesBadInput(t *testing.T) {
	c := server(t, func(string, []string) any { t.Error("no request expected"); return nil })
	for name, texts := range map[string][]string{
		"none":     nil,
		"blank":    {"  "},
		"too long": {strings.Repeat("x", MaxText+1)},
		"too many": make([]string, MaxBatch+1),
	} {
		if _, err := c.Embed(context.Background(), texts); !errors.Is(err, ErrInput) {
			t.Errorf("%s: err = %v, want ErrInput", name, err)
		}
	}
	if _, err := New("http://ollama:11434/v1", ""); err == nil {
		t.Error("a client without a model must be refused")
	}
	if _, err := New("unix:///tmp/x", "m"); err == nil {
		t.Error("a non-http endpoint must be refused")
	}
}
