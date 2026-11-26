package jobfiles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreStampFailureKeepsFilesArchived(t *testing.T) {
	s, _, root := stampStore(t)
	writeDone(t, s, "a")
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	archived := filepath.Join(root, s.archivedHome("command", "a"), "a")
	if err := os.WriteFile(archived+LogExt, []byte("output"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, restoreStampRel("command", "a")), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Unarchive("a"); !errors.Is(err, ErrRestoreStampWrite) {
		t.Errorf("restore error = %v", err)
	}
	for _, ext := range []string{".json", LogExt} {
		if _, err := os.Stat(archived + ext); err != nil {
			t.Error(err)
		}
	}
}

func TestRestoreStampRetriesUseEnvelopeHome(t *testing.T) {
	s, clock, root := stampStore(t)
	writeDone(t, s, "a")
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(root, s.archivedHome("command", "a"), "a.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Conflicting sidecars interrupt this attempt while the envelope is still archived.
	for _, home := range []string{KindFolder("command"), s.archivedHome("command", "a")} {
		if err := os.WriteFile(filepath.Join(root, home, "a"+LogExt), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Unarchive("a"); err == nil {
		t.Fatal("expected conflicting sidecars")
	}
	check := func(want time.Time) {
		t.Helper()
		at, ok, err := s.RestoredAt("a")
		if !ok || err != nil || !at.Equal(want) {
			t.Errorf("stamp = %v, %v, %v; want %v", at, ok, err, want)
		}
	}
	check(clock.now)
	if err := os.Remove(filepath.Join(root, KindFolder("command"), "a"+LogExt)); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Hour)
	if err := s.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	restored := clock.now
	check(restored)
	clock.now = clock.now.Add(time.Hour)
	if err := s.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	check(restored)
	after, err := os.Stat(filepath.Join(root, KindFolder("command"), "a.json"))
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("restore changed envelope mtime: %v, %v", after, err)
	}
}

func TestRestoreStampCleanup(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, _, root := stampStore(t)
			writeDone(t, s, "a")
			stamp := filepath.Join(root, restoreStampRel("command", "a"))
			if err := os.WriteFile(stamp, []byte("old stamp"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "archive" {
				err = s.Archive("a")
			} else {
				err = s.Delete("a", "test")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, home := range []string{KindFolder("command"), s.archivedHome("command", "a")} {
				if _, err := os.Stat(filepath.Join(root, home, "a.restored")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("stamp in %s: %v", home, err)
				}
			}
		})
	}
}

func TestRestoreStampMissingAndInvalid(t *testing.T) {
	s, _, root := stampStore(t)
	writeDone(t, s, "a")
	if err := s.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	lease, err := s.BeginPlacement("a")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if _, ok, err := s.RestoredAt("a"); ok || err != nil {
		t.Fatalf("missing: %v, %v", ok, err)
	}
	if err := os.WriteFile(filepath.Join(root, restoreStampRel("command", "a")), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RestoredAt("a"); !errors.Is(err, ErrRestoreStampInvalid) {
		t.Fatalf("invalid: %v", err)
	}
}
