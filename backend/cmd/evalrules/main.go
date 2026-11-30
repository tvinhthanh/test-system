// Command evalrules runs the rule-based investigation (triage.RulesModel)
// on cases read from a JSON Lines file, for the offline evaluation of
// QĐ-20 (experiment E01, ai-engine/). No database, no network: each line's
// "evidence" is what query.InvestigationEvidence would have built.
//
//	go run ./cmd/evalrules ../ai-engine/datasets/synthetic-v0/failures.jsonl > rules.jsonl
//
// Each output line: {"id", "model", "status", "category", "confidence",
// "evidence", "suggestedAction", "error"}; status is "done" or "error".
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/vinh/automation-testing-platform/backend/internal/triage"
)

type caseLine struct {
	ID       string          `json:"id"`
	Evidence json.RawMessage `json:"evidence"`
}

type prediction struct {
	ID     string `json:"id"`
	Model  string `json:"model"`
	Status string `json:"status"`
	triage.RulesHypothesis
	Error string `json:"error,omitempty"`
}

func run(in io.Reader, out io.Writer) (int, error) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	n := 0
	for line := 1; sc.Scan(); line++ {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var c caseLine
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil || c.ID == "" || len(c.Evidence) == 0 {
			return n, fmt.Errorf("line %d: want a JSON object with id and evidence", line)
		}
		p := prediction{ID: c.ID, Model: triage.RulesModel, Status: "done"}
		h, err := triage.InvestigateByRules(c.Evidence)
		if err != nil {
			p.Status, p.Error = "error", err.Error()
		} else {
			p.RulesHypothesis = h
		}
		if err := enc.Encode(p); err != nil {
			return n, err
		}
		n++
	}
	return n, sc.Err()
}

func main() {
	in := io.Reader(os.Stdin)
	if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: evalrules [cases.jsonl]  (stdin when omitted)")
		os.Exit(2)
	}
	if len(os.Args) == 2 {
		f, err := os.Open(os.Args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer f.Close()
		in = f
	}
	n, err := run(in, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "evalrules:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "evalrules: %d cases, model %s\n", n, triage.RulesModel)
}
