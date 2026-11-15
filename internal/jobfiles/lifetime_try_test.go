package jobfiles

import (
	"context"
	"errors"
	"testing"
)

func TestTryAuthorityIDIsNonblockingAndObservesWrapperClose(t *testing.T) {
	s := newFinalizationStore(t)
	ctx := context.Background()
	id, err := s.TryAuthorityID(ctx)
	if err != nil || id == "" || id != s.AuthorityID() {
		t.Fatalf("open generation: %q %v", id, err)
	}
	s.lifeMu.Lock()
	_, err = s.TryAuthorityID(ctx)
	s.lifeMu.Unlock()
	if !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("contended lifecycle: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.TryAuthorityID(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.TryAuthorityID(ctx); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed wrapper: %v", err)
	}
}
