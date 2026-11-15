package dag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestFailedReservationWorktreeDisposition(t *testing.T) {
	previous := &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("unknown prior write")}
	tests := []struct {
		name    string
		err     error
		discard bool
	}{
		{"definite no write", &runWriteDispositionError{RunID: "run", Cause: errors.New("refused")}, true},
		{"this write unknown", previous, false},
		{"earlier write unknown", &runWriteDispositionError{RunID: "run", Cause: errors.Join(errors.New("other"), previous)}, false},
		{"earlier catalog unknown", &runWriteDispositionError{RunID: "run", Cause: held("run_catalog_unconfirmed", "unavailable")}, false},
		{"unknown capacity", &runWriteDispositionError{RunID: "run", Cause: held("run_write_capacity", "unavailable")}, false},
		{"other run", &runWriteDispositionError{RunID: "other", Cause: errors.New("refused")}, false},
		{"missing disposition", errors.New("unknown"), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			discarded, retained := 0, 0
			failedReservationDisposition("run", test.err, func() { discarded++ }, func() { retained++ })
			if (discarded == 1) != test.discard || discarded+retained != 1 {
				t.Fatalf("discard=%d retain=%d", discarded, retained)
			}
		})
	}
	var logs bytes.Buffer
	s := &Store{log: slog.New(slog.NewTextHandler(&logs, nil))}
	s.failedReservationWorktree(context.Background(), &runDoc{RunID: "run"}, "task", "attempt", &worktreeDoc{Path: "synthetic-path", Branch: "synthetic-branch"}, previous)
	for _, want := range []string{"run", "task", "attempt", "synthetic-path", "synthetic-branch", "worktree kept"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("missing %q in diagnostic: %s", want, logs.String())
		}
	}
}
