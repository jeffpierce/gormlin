package contextcontrol

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type pendingRetryStore struct {
	seam.ContextRolloverStore
	item           seam.ContextRollover
	preparationErr error
	commits        int
}

func (s *pendingRetryStore) PreparePendingContextRollovers(context.Context) error {
	return s.preparationErr
}
func (s *pendingRetryStore) ListPendingContextRollovers(context.Context) ([]seam.ContextRollover, error) {
	return []seam.ContextRollover{s.item}, nil
}
func (s *pendingRetryStore) CommitContextRollover(_ context.Context, id seam.OpaqueID) (seam.ContextRollover, error) {
	s.commits++
	return s.item, nil
}

func TestCommittedRetrySkipsPalaceAndContinuesAfterPreparationError(t *testing.T) {
	preparation := errors.New("another intent could not be prepared")
	store := &pendingRetryStore{item: seam.ContextRollover{CommandID: "retry", Phase: "committed"}, preparationErr: preparation}
	// Palace and bootstrap are nil: a committed retry must not call either.
	a := Authority{Store: store}
	got, err := a.FinishPending(context.Background(), "")
	if !errors.Is(err, preparation) || len(got) != 1 || store.commits != 1 {
		t.Fatalf("got=%+v commits=%d err=%v", got, store.commits, err)
	}
}
