package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	in := strings.Join([]string{
		`{"id":"dns","evidence":{"failureContext":{"result":{"finalStatus":"failed"},"attempts":[{"status":"failed","message":"Error: page.goto: net::ERR_NAME_NOT_RESOLVED at https://x.test/"}]}}}`,
		``,
		`{"id":"bad","evidence":"not an object"}`,
	}, "\n")
	var out bytes.Buffer
	n, err := run(strings.NewReader(in), &out)
	if err != nil || n != 2 {
		t.Fatalf("run = %d, %v", n, err)
	}
	var got []prediction
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var p prediction
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			t.Fatal(err)
		}
		got = append(got, p)
	}
	if got[0].ID != "dns" || got[0].Status != "done" || got[0].Category != "env_infra" || len(got[0].Evidence) == 0 {
		t.Errorf("dns: %+v", got[0])
	}
	if got[1].Status != "error" || got[1].Error == "" {
		t.Errorf("bad evidence must be an error line, got %+v", got[1])
	}
	if _, err := run(strings.NewReader(`{"evidence":{}}`), &out); err == nil {
		t.Error("a line without id must stop the run")
	}
}

// The evaluation's synthetic set stays readable by the rules: every case
// gives a hypothesis (E01 measures what they say, not whether they parse).
func TestSyntheticSet(t *testing.T) {
	f, err := os.Open("../../../ai-engine/datasets/synthetic-v0/failures.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	n, err := run(f, &out)
	if err != nil || n < 30 {
		t.Fatalf("run = %d, %v", n, err)
	}
	if strings.Contains(out.String(), `"status":"error"`) {
		t.Errorf("a synthetic case did not parse as evidence:\n%s", out.String())
	}
}

func TestDocs(t *testing.T) {
	in := `{"id":"a","evidence":{"failureContext":{"result":{"displayName":"t"},"attempts":[{"status":"failed","message":"Error: password=hunter2 Timeout 30000ms"}]}}}`
	var out bytes.Buffer
	if n, err := docs(strings.NewReader(in), &out); err != nil || n != 1 {
		t.Fatalf("docs = %d, %v", n, err)
	}
	var d docLine
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.ID != "a" || len(d.SHA256) != 64 || !strings.Contains(d.Text, "Timeout #ms") || strings.Contains(d.Text, "hunter2") {
		t.Errorf("doc = %+v", d)
	}
}

// ai-engine/datasets/retrieval-v0/docs.jsonl is what the worker would embed
// for each failure of the retrieval set; the server runs the evaluation
// without Go, so the file is committed and must match.
// UPDATE_DOCS=1 go test ./cmd/evalrules -run TestRetrievalDocs rewrites it.
func TestRetrievalDocs(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "ai-engine", "datasets", "retrieval-v0")
	f, err := os.Open(filepath.Join(dir, "failures.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var want bytes.Buffer
	if _, err := docs(f, &want); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "docs.jsonl")
	if os.Getenv("UPDATE_DOCS") == "1" {
		if err := os.WriteFile(path, want.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (UPDATE_DOCS=1 writes it)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want.Bytes()) {
		t.Fatalf("%s differs from the worker's documents: UPDATE_DOCS=1 go test ./cmd/evalrules -run TestRetrievalDocs", path)
	}
}
