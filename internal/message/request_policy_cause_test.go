package message

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// The refusal cause is bounded so a multi-KB dependency error cannot become a
// multi-KB chat row (gormlin_bugs:291). The full redacted text still reaches
// the WARN receipt through policyCauseReceipt.
func TestPolicyUnavailableBoundsCause(t *testing.T) {
	long := strings.Repeat("a", 499) + "é" + strings.Repeat("b", 200)
	typed := policyUnavailable("admission_config", "Could not read live configuration snapshot for conversation chat", errors.New(long))
	cause, causeBytes, truncated := policyCauseReceipt(errors.New(long))
	if !truncated || causeBytes != len(long) || cause != long {
		t.Fatalf("receipt cause_bytes=%d truncated=%t cause=%q; want full %d bytes, truncated", causeBytes, truncated, cause, len(long))
	}
	// Byte 500 falls inside é (0xC3 0xA9), so the cut backs up to byte 499.
	want := strings.Repeat("a", 499) + policyCauseEllipsis
	if !strings.Contains(typed.Message, want) || !utf8.ValidString(typed.Message) {
		t.Fatalf("Message cause = %q; want cut on the rune boundary at %q", typed.Message, want)
	}
	if len(typed.UnderlyingCause.Message) > len("Could not read live configuration snapshot for conversation chat")+2+maxPolicyCauseBytes+len(policyCauseEllipsis) {
		t.Fatalf("bounded cause = %d bytes; want at most %d plus marker", len(typed.UnderlyingCause.Message), maxPolicyCauseBytes)
	}
	if strings.Contains(typed.Message, strings.Repeat("b", 200)) {
		t.Fatalf("Message kept the text past the cut: %q", typed.Message)
	}

	short := errors.New("injected reader failure")
	shortTyped := policyUnavailable("general_settings", "Could not read general settings snapshot for conversation chat", short)
	cause, causeBytes, truncated = policyCauseReceipt(short)
	if truncated || cause != short.Error() || causeBytes != len(short.Error()) {
		t.Fatalf("short receipt cause=%q bytes=%d truncated=%t; want the whole cause untouched", cause, causeBytes, truncated)
	}
	if !strings.Contains(shortTyped.Message, short.Error()) {
		t.Fatalf("short Message = %q; want the cause", shortTyped.Message)
	}
	if strings.Contains(shortTyped.Message, policyCauseEllipsis) {
		t.Fatalf("short Message = %q; want no cut marker", shortTyped.Message)
	}
}

// gormlin_bugs:291 (3): evidence only, no internal/diag change. This records
// CURRENT RedactOperatorSummary behaviour for the refusal path. The bearer
// token is redacted; a Windows path and a Postgres DSN password survive
// unchanged. A human decides whether internal/diag should cover them.
func TestPolicyUnavailableRedactionLeavesCauseText(t *testing.T) {
	const (
		windowsPath = `C:\Users\someone\AppData\Local\Gormlin\palace\x.db`
		dsn         = `postgres://user:secret@host:5432/db`
		token       = `abcDEF0123456789.token-signature`
	)
	raw := errors.New(`open ` + windowsPath + `: dial ` + dsn + `: Authorization: Bearer ` + token + `: EOF`)
	typed := policyUnavailable("admission_config", "Could not read live configuration snapshot for conversation chat", raw)
	t.Logf("Message = %q", typed.Message)
	t.Logf("UnderlyingCause.Message = %q", typed.UnderlyingCause.Message)

	if !strings.Contains(typed.Message, windowsPath) {
		t.Errorf("Message no longer keeps the Windows path; diag redaction changed, revisit this finding: %q", typed.Message)
	}
	if !strings.Contains(typed.Message, dsn) {
		t.Errorf("Message no longer keeps the Postgres DSN with its password; diag redaction changed, revisit this finding: %q", typed.Message)
	}
	if strings.Contains(typed.Message, token) || strings.Contains(typed.Message, "token-signature") {
		t.Errorf("Message kept the bearer token: %q", typed.Message)
	}
	if !strings.Contains(typed.Message, "Authorization: <redacted>") {
		t.Errorf("Message dropped the redacted authorization marker: %q", typed.Message)
	}
	if typed.UnderlyingCause.Message != strings.TrimSuffix(typed.Message, ". The next provider request was not sent.") {
		t.Errorf("underlying cause %q differs from the bounded message %q", typed.UnderlyingCause.Message, typed.Message)
	}
}
