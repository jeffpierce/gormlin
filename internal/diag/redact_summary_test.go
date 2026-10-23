package diag

import (
	"strings"
	"testing"
)

// The summary redactor drops credential-shaped argument text from tool rows
// and receipts, while RedactText (which also scrubs exec output the agent
// reads) must leave ordinary JSON field names alone.
func TestOperatorSummaryRedactsWithoutWideningRedactText(t *testing.T) {
	summary, _ := RedactOperatorSummary(`curl -u admin:hunter2 --cookie sid=abc123 https://bob:pw@example.com/x -H "Authorization: Bearer abc.def"`)
	for _, leaked := range []string{"hunter2", "sid=abc123", "bob:pw", "abc.def"} {
		if strings.Contains(summary, leaked) {
			t.Fatalf("summary leaked %q: %s", leaked, summary)
		}
	}
	output := `{"context_window": 200000, "keywords": ["a"], "text": "hello"}`
	if got, n := RedactText(output); got != output || n != 0 {
		t.Fatalf("RedactText changed ordinary exec output (%d redactions): %s", n, got)
	}
}
