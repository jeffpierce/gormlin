package conversation

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// Witnessed 2026-10-27 18:41 on a copy of a real profile: after a restart the operator's
// own message read "HUMAN", not "YOU", because the principal was minted anew
// by each process. It is the same principal after a restart.
func TestThePrincipalSurvivesARestart(t *testing.T) {
	h, err := homes.Open(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	hub.bind(h, slog.New(slog.DiscardHandler))
	resetLiveState()
	first, err := processPrincipal()
	if err != nil || first == "" {
		t.Fatalf("first principal %q, %v", first, err)
	}
	resetLiveState() // a new process
	second, err := processPrincipal()
	if err != nil || second != first {
		t.Fatalf("principal after restart %q (was %q), %v", second, first, err)
	}
}
