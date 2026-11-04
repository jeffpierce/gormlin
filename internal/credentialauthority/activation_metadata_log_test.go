package credentialauthority

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// The taskbar badge and alerts polls read activation metadata every 2 s; one
// unavailable route was 60 WARNs a minute and filled the warnings badge
// (2026-11-03 witness). Its transitions are WARN/INFO once; repeats are DEBUG.
func TestMetadataUnavailableWarnsOncePerTransition(t *testing.T) {
	var out bytes.Buffer
	a := &Authority{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	target := ResolveTarget{ReferenceID: "ref-1", RouteInstanceID: "route-1", Mode: "ordinary"}
	for range 5 {
		a.noteMetadataOutcome(target, unavailableFailure("metadata_grant_unavailable"))
	}
	a.noteMetadataOutcome(target, conflictFailure("metadata_identity_mismatch"))
	a.noteMetadataOutcome(target, nil)
	a.noteMetadataOutcome(target, nil)
	text := out.String()
	if got := strings.Count(text, "level=WARN"); got != 2 {
		t.Fatalf("WARN lines = %d, want 2 (first cause, changed cause):\n%s", got, text)
	}
	if got := strings.Count(text, "level=DEBUG"); got != 4 {
		t.Fatalf("DEBUG repeat lines = %d, want 4:\n%s", got, text)
	}
	if got := strings.Count(text, `level=INFO msg="activation metadata target available"`); got != 1 {
		t.Fatalf("recovery INFO lines = %d, want 1:\n%s", got, text)
	}
}
