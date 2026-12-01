package rerank

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type score struct {
	Index int     `json:"index"`
	Score float64 `json:"score"`
}

func server(t *testing.T, answer func(query string, texts []string) any) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string   `json:"query"`
			Texts     []string `json:"texts"`
			RawScores bool     `json:"raw_scores"`
		}
		if r.URL.Path != "/rerank" || json.NewDecoder(r.Body).Decode(&req) != nil || req.RawScores {
			http.Error(w, "bad request", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer(req.Query, req.Texts))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRerankKeepsTextOrder(t *testing.T) {
	c := server(t, func(q string, texts []string) any {
		// TEI answers best first, not in input order.
		out := []score{}
		for i := len(texts) - 1; i >= 0; i-- {
			out = append(out, score{i, float64(i+1) / 10})
		}
		return out
	})
	got, err := c.Rerank(context.Background(), "q", []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != 0.1 || got[1] != 0.2 || got[2] != 0.3 {
		t.Errorf("scores = %v", got)
	}
}

func TestRerankRefusesBadAnswers(t *testing.T) {
	for name, out := range map[string][]score{
		"too few":      {{0, 0.5}},
		"repeated":     {{0, 0.5}, {0, 0.4}},
		"out of [0,1]": {{0, 0.5}, {1, 3.2}},
		"bad index":    {{0, 0.5}, {7, 0.1}},
	} {
		t.Run(name, func(t *testing.T) {
			c := server(t, func(string, []string) any { return out })
			if _, err := c.Rerank(context.Background(), "q", []string{"a", "b"}); !errors.Is(err, ErrAnswer) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestRerankRefusesBadInput(t *testing.T) {
	c := server(t, func(string, []string) any { t.Error("no request expected"); return nil })
	for name, tc := range map[string]struct {
		q     string
		texts []string
	}{
		"no query": {"", []string{"a"}},
		"no texts": {"q", nil},
		"blank":    {"q", []string{" "}},
		"too long": {"q", []string{strings.Repeat("x", MaxText+1)}},
		"too many": {"q", make([]string, MaxTexts+1)},
	} {
		if _, err := c.Rerank(context.Background(), tc.q, tc.texts); !errors.Is(err, ErrInput) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := New("ftp://tei"); err == nil {
		t.Error("a non-http endpoint must be refused")
	}
}
