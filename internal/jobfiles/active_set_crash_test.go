package jobfiles

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestCrashBetweenEnvelopeWriteAndSetWriteIsNoticedAndRebuilt(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	if err := s.Write(Job{ID: "kept", Kind: "child", State: StateRunning, Title: "kept"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListActiveEnvelopes(""); err != nil { // enables and saves the set
		t.Fatal(err)
	}
	assertAllViews(t, "before the crash", s)

	// The process dies after the envelope reaches disk and before the set is
	// saved: persistence stops, the envelope is written.
	s.mu.Lock()
	s.aset.noPersist = true
	s.mu.Unlock()
	if err := s.Write(Job{ID: "lost", Kind: "child", State: StateRunning, Title: "lost"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mustPath(t, files, activeSetMarker)); err != nil {
		t.Fatalf("the pending marker was not down before the envelope write: %v", err)
	}
	saved, _, cause := s.loadActiveSetFile()
	if cause == "" {
		t.Fatalf("a set with a pending marker was trusted: %v", saved)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, _, logs2 := activeSetStore(t, files)
	got, err := s2.ListActiveEnvelopes("")
	if err != nil {
		t.Fatal(err)
	}
	if m := mapOf(got); len(m) != 2 || m["lost"].ID == "" || m["kept"].ID == "" {
		t.Fatalf("restart after the crash lists %v", got)
	}
	line := logs2.logLine(t, "jobs active set loaded")
	if line == nil || line["source"] != "rebuilt" || !strings.Contains(fmt.Sprint(line["cause"]), "pending marker") {
		t.Fatalf("rebuild not logged with its cause: %v", line)
	}
	assertAllViews(t, "after the rebuild", s2)
}

func TestSetFileProblemsFallBackToTheFullBuildWithTheCause(t *testing.T) {
	for name, tamper := range map[string]func(*testing.T, *filestore.Store){
		"missing": func(t *testing.T, f *filestore.Store) { _ = f.Remove(activeSetFile) },
		"unreadable": func(t *testing.T, f *filestore.Store) {
			os.WriteFile(mustPath(t, f, activeSetFile), []byte("{nope"), 0o600)
		},
		"version": func(t *testing.T, f *filestore.Store) { _ = f.WriteJSON(activeSetFile, activeSetDoc{Version: 99}) },
		"finished entry": func(t *testing.T, f *filestore.Store) {
			_ = f.WriteJSON(activeSetFile, activeSetDoc{Version: activeSetVersion, Jobs: []Job{{ID: "x", Kind: "command", State: StateDone}}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, files, _ := activeSetStore(t, nil)
			if err := s.Write(Job{ID: "a", Kind: "child", State: StateRunning}); err != nil {
				t.Fatal(err)
			}
			s.ListActiveEnvelopes("")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			tamper(t, files)
			s2, _, logs := activeSetStore(t, files)
			got, err := s2.ListActiveEnvelopes("")
			if err != nil || len(got) != 1 || got[0].ID != "a" {
				t.Fatalf("listing after %s: %v %v", name, got, err)
			}
			if line := logs.logLine(t, "jobs active set loaded"); line == nil || line["source"] != "rebuilt" || line["cause"] == "" {
				t.Fatalf("%s: %v", name, line)
			}
		})
	}
}

func TestChangeBeforeTheSetIsOpenedRebuildsInsteadOfTrustingTheFile(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	s.Write(Job{ID: "a", Kind: "child", State: StateRunning})
	s.ListActiveEnvelopes("")
	s.Close()
	s2, _, logs := activeSetStore(t, files)
	if err := s2.Write(Job{ID: "b", Kind: "child", State: StateRunning}); err != nil { // before ListActiveEnvelopes
		t.Fatal(err)
	}
	got, err := s2.ListActiveEnvelopes("")
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if line := logs.logLine(t, "jobs active set loaded"); line == nil || line["source"] != "rebuilt" || line["cause"] != "jobs changed before the active set was opened" {
		t.Fatalf("%v", line)
	}
	assertAllViews(t, "after the rebuild", s2)
}
