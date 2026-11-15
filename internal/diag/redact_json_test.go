package diag

import (
	"encoding/json"
	"strings"
	"testing"
)

// Synthetic counterexamples only; no real credentials or profile material.
func TestBalancedSensitiveJSONValues(t *testing.T) {
	for _, input := range []string{
		`run '{"credential":{"name":"u","value":"fixture-secret"},"status":"keep"}'`,
		`{"credential":["fixture-secret",{"nested":["fixture-secret"]}],"status":"keep"}`,
		`{"cre\u0064ential":{"value":"fixture-secret","escaped":"brace } and quote \""},"status":"keep"}`,
		`{"wrapper":{"password":"fixture-secret"},"status":"keep"}`,
		`echo "{\"credential\":{\"name\":\"u\",\"value\":\"fixture-secret\"},\"status\":\"keep\"}"`,
	} {
		for name, redact := range map[string]func(string) (string, int){"summary": RedactOperatorSummary, "raw": RedactText} {
			safe, n := redact(input)
			if n == 0 || strings.Contains(safe, "fixture-secret") || !strings.Contains(safe, "keep") {
				t.Fatalf("%s: input=%q safe=%q replacements=%d", name, input, safe, n)
			}
		}
		safe, n := RedactTextPreservingLength(input)
		if n == 0 || len(safe) != len(input) || strings.Contains(safe, "fixture-secret") {
			t.Fatalf("offset projection: %q (%d)", safe, n)
		}
	}
}

func TestSensitiveJSONTruncationAndOrdinaryOutput(t *testing.T) {
	for _, input := range []string{
		`{"credential":{"name":"u","value":"fixture-secret"`,
		`{"password":"fixture-secret`,
		`{"credential":["fixture-secret",{"more":"fixture-secret"}`,
	} {
		safe, n := RedactOperatorSummary(input)
		if n == 0 || strings.Contains(safe, "fixture-secret") {
			t.Fatalf("truncated value leaked: %q", safe)
		}
	}
	ordinary := `{"context_window":200000,"token_count":12,"text":"hello","content":{"public":"needed"},"keywords":["one"]}`
	if safe, n := RedactText(ordinary); safe != ordinary || n != 0 {
		t.Fatalf("ordinary output changed: %q", safe)
	}
	safe, _ := RedactOperatorSummary(`{"credential":{"a":1,"b":[2,3]},"status":"keep"}`)
	if !json.Valid([]byte(safe)) {
		t.Fatalf("redaction broke JSON: %q", safe)
	}
}
