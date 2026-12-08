package toolperm

import (
	"strings"
	"testing"
)

func TestExactSendPreviewShowsReadableLinesAndWarnsOnRetry(t *testing.T) {
	_, got, err := (ExactEffect{Kind: ExactSend, Connector: "ms365", Account: "sender@example.test",
		Tool: "send-mail", SchemaVersion: "sha", Recipients: []string{"To: Alice & Co <alice@example.test>"},
		Content: "Subject: Q4 & next <draft>\nBody:\n  First line\n  Second line"}).display()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Sending account: sender@example.test", "To: Alice & Co <alice@example.test>", "Subject: Q4 & next <draft>", "First line\n    Second line", "earlier attempt may already have gone out"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q from %q", want, got)
		}
	}
	if strings.Contains(got, `\n`) {
		t.Fatalf("escaped line breaks: %q", got)
	}
}

func TestExactSendPreviewMakesHiddenControlsVisible(t *testing.T) {
	if got := visibleSendText("A\u202eB\nCc:", false); got != "A[U+202E]B[U+000A]Cc:" {
		t.Fatalf("%q", got)
	}
}
