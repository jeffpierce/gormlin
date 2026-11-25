package jobfiles

import (
	"os"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestGenericWriteProtectsRetainedKindAcrossHomes(t *testing.T) {
	for _, archived := range []bool{false, true} {
		name := "active"
		if archived {
			name = "archive"
		}
		t.Run(name, func(t *testing.T) {
			s := newFinalizationStore(t)
			initial := Job{ID: "shared", Kind: "dag", State: StateDone, Title: "original"}
			if err := s.Write(initial); err != nil {
				t.Fatal(err)
			}
			if archived {
				if err := s.Archive(initial.ID); err != nil {
					t.Fatal(err)
				}
			}
			before, wasArchived, err := s.ReadRetained(initial.ID)
			if err != nil || wasArchived != archived {
				t.Fatalf("read before: %v %v", wasArchived, err)
			}
			files, err := filestore.New(s.files.Root(), nil)
			if err != nil {
				t.Fatal(err)
			}
			peer := New(files, nil)
			defer peer.Close()
			stamp := s.RetainedStamp()
			var notify func()
			err = peer.WriteDeferred(Job{ID: initial.ID, Kind: "command", State: StateDone}, &notify)
			if err == nil || notify != nil || s.RetainedStamp() != stamp {
				t.Fatalf("wrong-kind write entered or changed state: %v", err)
			}
			got, gotArchived, err := s.ReadRetained(initial.ID)
			if err != nil || gotArchived != archived || !reflect.DeepEqual(got, before) {
				t.Fatalf("retained identity changed: %+v %v %v", got, gotArchived, err)
			}
			before.Title = "legitimate same-kind update"
			if err = peer.Write(before); err != nil {
				t.Fatalf("same-kind update: %v", err)
			}
			got, gotArchived, err = s.ReadRetained(initial.ID)
			if err != nil || gotArchived != archived || got.Title != before.Title {
				t.Fatalf("same-kind write: %+v %v %v", got, gotArchived, err)
			}
		})
	}
}

func TestGenericWritePreservesUnreadableRetainedIdentity(t *testing.T) {
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "broken", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	path, err := s.files.Path("jobs/dag/broken.json")
	if err != nil {
		t.Fatal(err)
	}
	original := []byte("{broken envelope")
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	stamp := s.RetainedStamp()
	var notify func()
	err = s.WriteDeferred(Job{ID: "broken", Kind: "command", State: StateDone}, &notify)
	if err == nil || notify != nil || s.RetainedStamp() != stamp {
		t.Fatalf("unreadable replacement was attempted: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(original) {
		t.Fatalf("unreadable evidence changed: %q %v", data, err)
	}
}

func TestConcurrentGenericDifferentKindKeepsOneOwner(t *testing.T) {
	s := newFinalizationStore(t)
	files, err := filestore.New(s.files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := New(files, nil)
	defer peer.Close()
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, x := range []struct {
		store *Store
		kind  string
	}{{s, "dag"}, {peer, "command"}} {
		go func(store *Store, kind string) {
			<-start
			results <- store.Write(Job{ID: "race", Kind: kind, State: StateDone})
		}(x.store, x.kind)
	}
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("want one owner: %v / %v", a, b)
	}
	got, _, err := s.ReadRetained("race")
	if err != nil || (got.Kind != "dag" && got.Kind != "command") {
		t.Fatalf("retained owner: %+v %v", got, err)
	}
}
