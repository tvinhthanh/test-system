package triage

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The offline evaluation (QĐ-20, ai-engine/) replays the investigation
// agent against local models. It must send what this package sends, so the
// contract lives in one file both sides read: a change here that is not
// copied there fails this test. UPDATE_CONTRACT=1 go test ./internal/triage
// -run TestInvestigationContract rewrites the copy.
func TestInvestigationContract(t *testing.T) {
	want, err := json.MarshalIndent(map[string]any{
		"promptVersion": investigationPromptVersion,
		"system":        investigationSystem,
		"instruction":   investigationInstruction,
		"schema":        investigationSchema,
		"maxTokens":     investigationMaxTokens,
		"maxTurns":      investigationMaxTurns,
		"maxTools":      investigationMaxTools,
		"tools":         investigationTools,
		"composite":     investigationComposite,
		"firstTool":     "failure_context",
		"firstToolKey":  "failureContext",
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	path := filepath.Join("..", "..", "..", "ai-engine", "contracts", investigationPromptVersion+".json")
	if os.Getenv("UPDATE_CONTRACT") == "1" {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (UPDATE_CONTRACT=1 writes it)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Fatalf("%s differs from the agent's contract: run UPDATE_CONTRACT=1 go test ./internal/triage -run TestInvestigationContract and review the diff", path)
	}
}
