package dag

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// A held run doc whose envelope an older boot pass stamped interrupted is the
// restart disagreement: the Board lists the run holding while the host badge
// counts 0. Loading the runs puts the envelope back to the run doc's state.
func TestLoadMatchesEnvelopeToRunDoc(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run-held", State: "held", CreatedAt: now(), Title: "stuck", Tasks: []*taskDoc{{State: "failed"}, {State: "pending"}}}
	if err := s.persist(run); err != nil {
		t.Fatal(err)
	}
	env, err := h.Jobs.Read("run-held")
	if err != nil {
		t.Fatal(err)
	}
	env.State, env.Cause = jobfiles.StateInterrupted, "Gormlin stopped while this job was held."
	if err := h.Jobs.Write(env); err != nil {
		t.Fatal(err)
	}

	reloaded := &Store{homes: h, log: slog.Default()}
	if err := reloaded.readAll(func([]*runDoc) error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := h.Jobs.Read("run-held")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != jobfiles.StateHeld || got.Cause != "blocked_by_failed_tasks" {
		t.Fatalf("envelope after load = %s / %q; want held / blocked_by_failed_tasks", got.State, got.Cause)
	}
}
