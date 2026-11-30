package triage

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func docEvidence(t *testing.T, message, stack string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"failureContext": map[string]any{
			"result":      map[string]any{"displayName": "checkout › pays with card", "filePath": "tests/checkout.spec.ts", "finalStatus": "failed"},
			"environment": "staging",
			"attempts": []map[string]any{
				{"status": "failed", "message": "first attempt, older", "stack": ""},
				{"status": "failed", "message": message, "stack": stack},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFailureDocument(t *testing.T) {
	stack := strings.Join([]string{
		"    at /repo/node_modules/playwright-core/lib/client.js:10:5",
		"    at /repo/tests/checkout.spec.ts:41:52",
		"    at node:internal/process/task_queues:95:5",
		"    at /repo/tests/helpers/pay.ts:7:3",
	}, "\n")
	d, err := BuildFailureDocument(docEvidence(t, "TimeoutError: locator.click: Timeout 30000ms exceeded.\nCall log:\n  - waiting for getByTestId('checkout-btn')", stack))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"test: checkout › pays with card", "file: tests/checkout.spec.ts", "environment: staging",
		"error: TimeoutError: locator.click: Timeout #ms exceeded.", "waiting for getByTestId('checkout-btn')",
		"at /repo/tests/checkout.spec.ts:#:#", "at /repo/tests/helpers/pay.ts:#:#",
	} {
		if !strings.Contains(d.Text, want) {
			t.Errorf("document lacks %q:\n%s", want, d.Text)
		}
	}
	if strings.Contains(d.Text, "node_modules") || strings.Contains(d.Text, "node:internal") || strings.Contains(d.Text, "older") {
		t.Errorf("document keeps runner frames or an older attempt:\n%s", d.Text)
	}
	// Same failure, different timeout and line numbers: same document.
	d2, _ := BuildFailureDocument(docEvidence(t, "TimeoutError: locator.click: Timeout 15000ms exceeded.\nCall log:\n  - waiting for getByTestId('checkout-btn')", strings.ReplaceAll(stack, "41:52", "44:9")))
	if d2.SHA256 != d.SHA256 || len(d.SHA256) != 64 {
		t.Errorf("folded documents differ:\n%s\n---\n%s", d.Text, d2.Text)
	}
	if _, err := BuildFailureDocument(json.RawMessage(`{"failureContext":{"attempts":[{"status":"failed","message":" "}]}}`)); err == nil {
		t.Error("evidence without an error message must not make a document")
	}
}

func TestFailureDocumentRedacts(t *testing.T) {
	// Fake values, assembled at run time so secret scanners do not flag the
	// source (they are not keys of anything).
	jwt := "eyJ" + "hbGciOiJIUzI1NiJ9." + "eyJ" + "zdWIiOiIxMjM0NTY3ODkwIn0." + "c2lnbmF0dXJlLXZhbHVl"
	skKey := "sk-" + "proj-" + strings.Repeat("ab", 10)
	awsKey := "AKIA" + strings.Repeat("Q", 16)
	secrets := []string{
		"hunter2pass", jwt, skKey, "qa-buyer@example.com", "s3cr3tCookieValue", awsKey, "tok_live_998877", "dXNlcjpwYXNz",
	}
	message := "Error: login failed for qa-buyer@example.com with password=hunter2pass\n" +
		"GET https://admin:s3cr3tPw@staging.shop.test/api?token=tok_live_998877&page=2\n" +
		"Authorization: Bearer " + jwt + "\n" +
		"Cookie: session=s3cr3tCookieValue; theme=dark\n" +
		"key " + skKey + " and " + awsKey + "\n" +
		"proxy-authorization: Basic dXNlcjpwYXNz\n" +
		"worker process exited unexpectedly (code=137)"
	d, err := BuildFailureDocument(docEvidence(t, message, ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range append(secrets, "s3cr3tPw") {
		if strings.Contains(d.Text, s) {
			t.Errorf("document leaks %q:\n%s", s, d.Text)
		}
	}
	// What explains the failure stays.
	for _, want := range []string{"login failed", "staging.shop.test/api", "page=#", "code=#"} {
		if !strings.Contains(d.Text, want) {
			t.Errorf("redaction removed %q:\n%s", want, d.Text)
		}
	}
}

func TestFailureDocumentBounds(t *testing.T) {
	d, err := BuildFailureDocument(docEvidence(t, "Error: "+strings.Repeat("ồ", 3000), strings.Repeat("    at /repo/tests/a.spec.ts:1:1\n", 40)))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Text) > MaxFailureDocument || !utf8.ValidString(d.Text) {
		t.Errorf("document is %d bytes, valid UTF-8: %v", len(d.Text), utf8.ValidString(d.Text))
	}
	if n := strings.Count(d.Text, "  at "); n > 8 {
		t.Errorf("%d stack frames, want at most 8", n)
	}
}
