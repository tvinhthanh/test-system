// Command evalrules runs the rule-based investigation (triage.RulesModel)
// on cases read from a JSON Lines file, for the offline evaluation of
// QĐ-20 (experiment E01, ai-engine/). No database, no network: each line's
// "evidence" is what query.InvestigationEvidence would have built.
//
//	go run ./cmd/evalrules ../ai-engine/datasets/synthetic-v0/failures.jsonl > rules.jsonl
//	go run ./cmd/evalrules -docs ../ai-engine/datasets/retrieval-v0/failures.jsonl > docs.jsonl
//
// Each output line of the default mode: {"id", "model", "status",
// "category", "confidence", "evidence", "suggestedAction", "error"}; status
// is "done" or "error".
//
// -docs prints the failure document each case would be embedded as
// (triage.BuildFailureDocument, the worker's own function): {"id", "text",
// "sha256"} — what the retrieval evaluation (QĐ-20 week 6) searches.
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

type docLine struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	SHA256 string `json:"sha256"`
	Error  string `json:"error,omitempty"`
}

func run(in io.Reader, out io.Writer) (int, error)  { return each(in, out, rulesLine) }
func docs(in io.Reader, out io.Writer) (int, error) { return each(in, out, docLineFor) }

func rulesLine(c caseLine) any {
	p := prediction{ID: c.ID, Model: triage.RulesModel, Status: "done"}
	h, err := triage.InvestigateByRules(c.Evidence)
	if err != nil {
		p.Status, p.Error = "error", err.Error()
	} else {
		p.RulesHypothesis = h
	}
	return p
}

func docLineFor(c caseLine) any {
	d, err := triage.BuildFailureDocument(c.Evidence)
	if err != nil {
		return docLine{ID: c.ID, Error: err.Error()}
	}
	return docLine{ID: c.ID, Text: d.Text, SHA256: d.SHA256}
}

func each(in io.Reader, out io.Writer, line func(caseLine) any) (int, error) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	n := 0
	for i := 1; sc.Scan(); i++ {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var c caseLine
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil || c.ID == "" || len(c.Evidence) == 0 {
			return n, fmt.Errorf("line %d: want a JSON object with id and evidence", i)
		}
		if err := enc.Encode(line(c)); err != nil {
			return n, err
		}
		n++
	}
	return n, sc.Err()
}

func main() {
	in := io.Reader(os.Stdin)
	args, mode, what := os.Args[1:], run, "cases, model "+triage.RulesModel
	if len(args) > 0 && args[0] == "-docs" {
		args, mode, what = args[1:], docs, "failure documents"
	}
	if len(args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: evalrules [-docs] [cases.jsonl]  (stdin when omitted)")
		os.Exit(2)
	}
	if len(args) == 1 {
		f, err := os.Open(args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer f.Close()
		in = f
	}
	n, err := mode(in, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "evalrules:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "evalrules: %d %s\n", n, what)
}
