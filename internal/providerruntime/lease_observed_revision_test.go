package providerruntime

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A lease request no longer fails because some setting was saved since the
// caller read the revision: it reaches the real checks (here: no such binding).
func TestAcquireIgnoresObservedRevision(t *testing.T) {
	r := New(Options{})
	defer r.Close()
	candidate, err := r.PrepareRoutes(1, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Activate(context.Background(), 0, candidate, func(context.Context, ActivationProposal) (CommitState, error) { return Committed, nil }); err != nil {
		t.Fatal(err)
	}
	for _, observed := range []uint64{0, 1, 7} {
		_, err = r.Acquire(context.Background(), observed, "no-such-binding", seam.ExecutionModeOrdinary)
		var runtimeErr *Error
		if !errors.As(err, &runtimeErr) || runtimeErr.Code != "ERR-RUNTIME-BINDING-MISSING" {
			t.Fatalf("observed revision %d: got %v, want the binding-missing check", observed, err)
		}
	}
}
