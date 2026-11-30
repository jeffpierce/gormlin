package dag

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An automatic retry whose save could not be confirmed is handed back to the
// caller with the store's unconfirmed-write cause, not taken as a refusal that
// moves the task to its next wait. An ordinary refusal is still handled here.
func TestUnconfirmedTransientStartIsHandedBack(t *testing.T) {
	unconfirmed := fmt.Errorf("retry: %w", &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("synthetic read-back failure")})
	got := transientStartUnsettled(context.Background(), unconfirmed)
	if got == nil {
		t.Fatal("an unconfirmed retry save was taken as a refusal")
	}
	var typed seam.TypedError
	if !errors.As(got, &typed) || typed.Code != seam.CodeDAGHeld || typed.UnderlyingCause.Type != "run_write_unconfirmed" {
		t.Fatalf("handed-back error lacks the unconfirmed-write cause: %v", got)
	}
	notEntered := &runWriteDispositionError{RunID: "run", AttemptedHere: false, Cause: errors.New("synthetic refusal before the write")}
	for _, refused := range []error{notEntered, held("retry_refused", "synthetic refusal")} {
		if err := transientStartUnsettled(context.Background(), refused); err != nil {
			t.Fatalf("an ordinary refusal was handed back: %v", err)
		}
	}
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	if err := transientStartUnsettled(closed, held("retry_refused", "synthetic refusal")); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed context: %v", err)
	}
}
