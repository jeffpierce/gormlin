package toolperm

import (
	"strings"
	"testing"
)

func TestExactSendPreviewShowsReadableLinesAndWarnsOnRetry(t *testing.T) {
	effect := ExactEffect{Kind: ExactSend, Connector: "ms365", Account: "sender@example.test", From: "Other mailbox <other@example.test>",
		Tool: "send-mail", SchemaVersion: "sha", Recipients: []string{"To: Alice & Co <alice@example.test>"},
		Content: "Subject: Q4 & next <draft>\nBody:\n  First line\n  Second line"}
	_, got, err := effect.display()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Sends as: sender@example.test, From: Other mailbox <other@example.test>", "To: Alice & Co <alice@example.test>", "Subject: Q4 & next <draft>", "First line\n    Second line"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q from %q", want, got)
		}
	}
	if strings.Contains(got, `\n`) {
		t.Fatalf("escaped line breaks: %q", got)
	}
	if !strings.HasPrefix(got, "Sends as:") || strings.Contains(got, "earlier attempt") {
		t.Fatalf("wrong first-prompt header: %q", got)
	}
	effect.RetryAfterUncertain = true
	if _, retry, err := effect.display(); err != nil || !strings.Contains(retry, "earlier attempt may already have gone out") {
		t.Fatalf("uncertain retry: %q, %v", retry, err)
	}
}

func TestExactSendPreviewMakesHiddenControlsVisible(t *testing.T) {
	if got := visibleSendText("A\u202eB\nCc:", false); got != "A[U+202E]B[U+000A]Cc:" {
		t.Fatalf("%q", got)
	}
}
