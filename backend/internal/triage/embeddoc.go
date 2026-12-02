package triage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ---- Failure documents (QĐ-20, ADR-002 §2.2) --------------------------------
//
// What gets embedded for a failed result: who failed (test, file,
// environment), how (the error, with numbers and ids folded so a 30000 ms
// and a 15000 ms timeout on the same locator read alike) and where (at most
// eight stack frames from the test's own code). Never screenshots, logs,
// headers, cookies or environment variables; secrets that reached the error
// text are replaced before anything is cut, so a cut cannot leave half a
// token behind.

// MaxFailureDocument bounds a document in bytes (embed.MaxText is larger).
const MaxFailureDocument = 2048

// FailureDocument is the text embedded for one failed result, and its hash
// (stored with the vector, so an unchanged document is not embedded twice).
type FailureDocument struct {
	Text   string
	SHA256 string
}

var errNoFailure = errors.New("triage: the evidence has no failed attempt to describe")

var (
	redactions = []struct {
		re   *regexp.Regexp
		with string
	}{
		// user:password@ in URLs, before the email rule eats the host.
		{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`), "${1}<credentials>@"},
		{regexp.MustCompile(`(?i)\b(authorization|proxy-authorization)\s*[:=]\s*("[^"]*"|'[^']*'|[^\n,;]+)`), "$1: <redacted>"},
		{regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9._~+/=-]{8,}`), "Bearer <redacted>"},
		{regexp.MustCompile(`(?i)\b(set-cookie|cookie)\s*[:=]\s*[^\n]+`), "$1: <redacted>"},
		{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), "<jwt>"},
		{regexp.MustCompile(`\b(sk|pk|rk)-[A-Za-z0-9_-]{16,}|\bAKIA[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9]{20,}|\batp_[a-z]+_[A-Za-z0-9]{16,}`), "<key>"},
		{regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|session|sig|signature)(["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s&,;"']+)`), "$1$2<redacted>"},
		{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "<email>"},
	}
	// Numbers and long hex ids fold to '#', like errorKey does in SQL.
	numbersAndIDs = regexp.MustCompile(`(?i)[0-9a-f]{8,}|[0-9]+`)
	spaces        = regexp.MustCompile(`[ \t]+`)
	stackFrame    = regexp.MustCompile(`^\s*at\s`)
	// Frames that say nothing about the test: the runner and dependencies.
	foreignFrame = regexp.MustCompile(`node_modules|node:internal|/playwright-core/|\(internal/|<anonymous>`)
)

// Redact replaces secrets and personal data in failure text.
func Redact(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// cutText cuts at n bytes without splitting a UTF-8 sequence.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func fold(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(numbersAndIDs.ReplaceAllString(s, "#"), " "))
}

// BuildFailureDocument reads evidence shaped like query.InvestigationEvidence
// and describes the last failed attempt.
func BuildFailureDocument(raw json.RawMessage) (FailureDocument, error) {
	var ev ruleEvidence
	if err := json.Unmarshal(raw, &ev); err != nil {
		return FailureDocument{}, err
	}
	var ctx struct {
		FailureContext struct {
			Result struct {
				FilePath string `json:"filePath"`
			} `json:"result"`
		} `json:"failureContext"`
	}
	_ = json.Unmarshal(raw, &ctx)
	fc := ev.FailureContext
	message, stack := "", ""
	for i := len(fc.Attempts) - 1; i >= 0; i-- {
		if a := fc.Attempts[i]; strings.TrimSpace(a.Message) != "" {
			message, stack = a.Message, a.Stack
			break
		}
	}
	if message == "" {
		return FailureDocument{}, errNoFailure
	}
	message = Redact(message)
	var b strings.Builder
	line := func(label, value string, max int) {
		if value = strings.TrimSpace(value); value != "" {
			b.WriteString(label)
			b.WriteString(": ")
			b.WriteString(cutText(value, max))
			b.WriteByte('\n')
		}
	}
	line("test", Redact(fc.Result.DisplayName), 200)
	line("file", Redact(ctx.FailureContext.Result.FilePath), 200)
	line("environment", fc.Environment, 60)
	line("status", fc.Result.FinalStatus, 20)
	line("error", fold(firstLineOf(message)), 300)
	if rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(message), firstLineOf(message))); rest != "" {
		line("detail", fold(rest), 900)
	}
	frames := 0
	for _, f := range strings.Split(Redact(stack), "\n") {
		if frames == 8 {
			break
		}
		if !stackFrame.MatchString(f) || foreignFrame.MatchString(f) {
			continue
		}
		if frames == 0 {
			b.WriteString("stack:\n")
		}
		b.WriteString("  ")
		b.WriteString(cutText(fold(f), 200))
		b.WriteByte('\n')
		frames++
	}
	text := cutText(strings.TrimSpace(b.String()), MaxFailureDocument)
	sum := sha256.Sum256([]byte(text))
	return FailureDocument{Text: text, SHA256: hex.EncodeToString(sum[:])}, nil
}
