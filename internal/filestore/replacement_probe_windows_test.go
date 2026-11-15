//go:build windows

package filestore

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsReplacementProbeOnlyClassifiesPreRenameDenial(t *testing.T) {
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WriteJSON("job.json", map[string]int{"version": 1}); err != nil {
		t.Fatal(err)
	}
	name, err := s.Path("job.json")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := s.WriteJSONWithReplacementProbe("job.json", map[string]int{"version": 2})
	if !blocked || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		reader.Close()
		t.Fatalf("pre-rename sharing denial: %v %v", blocked, err)
	}
	if err = reader.Close(); err != nil {
		t.Fatal(err)
	}
	blocked, err = s.WriteJSONWithReplacementProbe("job.json", map[string]int{"version": 2})
	if blocked || err != nil {
		t.Fatalf("replacement after close: %v %v", blocked, err)
	}
	var late *os.File
	var lateErr error
	blocked, err = s.writeJSON("job.json", map[string]int{"version": 3}, true, func() { late, lateErr = os.Open(name) })
	if late != nil {
		defer late.Close()
	}
	if lateErr != nil {
		t.Fatalf("late reader did not open after probe: %v", lateErr)
	}
	if blocked || err == nil {
		t.Fatalf("post-probe rename failure was misclassified: %v %v", blocked, err)
	}
	blocked, err = s.WriteJSONWithReplacementProbe("new.json", map[string]int{"version": 1})
	if blocked || err != nil {
		t.Fatalf("absent destination creation: %v %v", blocked, err)
	}
}
