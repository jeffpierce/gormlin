//go:build windows

package jobfiles

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

// A sharing violation reported after the replacement (an antivirus or indexer
// holding the file) fails that one write only; the next write of the job works.
func TestInjectedSharingErrorAfterWriteDoesNotBlockTheJob(t *testing.T) {
	s := newFinalizationStore(t)
	write := s.files.WriteJSON
	fail := true
	s.writeJSON = func(name string, value any) error {
		if err := write(name, value); err != nil {
			return err
		}
		if fail {
			return windows.ERROR_SHARING_VIOLATION
		}
		return nil
	}
	if err := s.Write(Job{ID: "injected", Kind: "dag", State: StateDone}); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("injected error: %v", err)
	}
	fail = false
	if err := s.Write(Job{ID: "injected", Kind: "dag", State: StateFailed, Cause: "next"}); err != nil {
		t.Fatalf("write after the sharing violation: %v", err)
	}
	if got, err := s.Read("injected"); err != nil || got.Cause != "next" {
		t.Fatalf("read after the sharing violation: %+v %v", got, err)
	}
}
