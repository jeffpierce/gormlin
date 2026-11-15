//go:build windows

package jobfiles

import (
	"context"
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestInjectedSharingErrorAfterWriteRemainsUncertain(t *testing.T) {
	s := newFinalizationStore(t)
	write := s.files.WriteJSON
	s.writeJSON = func(name string, value any) error {
		if err := write(name, value); err != nil {
			return err
		}
		return windows.ERROR_SHARING_VIOLATION
	}
	if err := s.Write(Job{ID: "injected", Kind: "dag", State: StateDone}); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("injected error: %v", err)
	}
	claim, _, _, err := s.ClaimUncertainWrite("injected")
	if err != nil {
		t.Fatalf("injected error lost marker: %v", err)
	}
	if err = claim.Sync(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	guard, err := claim.TryCommit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	claim.Close()
}
