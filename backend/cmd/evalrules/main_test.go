package main

import (
	"bytes"
	"encoding/json"
	"os"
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
