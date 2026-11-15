package jobfiles

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestDeleteIfUnchangedFencesStaleOwner(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	original := Job{ID: "retained", Kind: "dag", State: StateDone, Title: "before"}
	if err := s.Write(original); err != nil {
		t.Fatal(err)
	}
	verified, _, err := s.ReadRetained(original.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := verified
	changed.Title = "later owner update"
	if err := s.Write(changed); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIfUnchanged(verified, "operator"); err == nil {
		t.Fatal("a changed envelope was deleted using stale evidence")
	}
	current, _, err := s.ReadRetained(original.ID)
	if err != nil || current.Title != changed.Title {
		t.Fatalf("updated envelope was not preserved: %+v, %v", current, err)
	}
	if err := s.DeleteIfUnchanged(current, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(changed); err == nil {
		t.Fatal("stale owner recreated a deleted identity")
	}
	if _, _, err := s.ReadRetained(original.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted envelope was recreated or had an unexpected error: %v", err)
	}
}

func TestDeleteIfUnchangedRacesOwnerWrite(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "race", Kind: "dag", State: StateDone, Title: "verified"}); err != nil {
		t.Fatal(err)
	}
	verified, _, err := s.ReadRetained("race")
	if err != nil {
		t.Fatal(err)
	}
	changed := verified
	changed.Title = "new owner evidence"
	start := make(chan struct{})
	var writeErr, deleteErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); <-start; writeErr = s.Write(changed) }()
	go func() { defer wg.Done(); <-start; deleteErr = s.DeleteIfUnchanged(verified, "operator") }()
	close(start)
	wg.Wait()
	if writeErr == nil && deleteErr == nil {
		t.Fatal("both stale-evidence deletion and concurrent write succeeded")
	}
	if writeErr == nil {
		current, _, err := s.ReadRetained("race")
		if err != nil || current.Title != changed.Title {
			t.Fatalf("successful new evidence was lost: %+v, %v", current, err)
		}
	} else if deleteErr == nil {
		if _, _, err := s.ReadRetained("race"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("successful deletion was not retained: %v", err)
		}
	} else {
		t.Fatalf("neither operation succeeded: write %v, delete %v", writeErr, deleteErr)
	}
}

func TestWriteIfAbsentPreservesArchivedAndDeletedIdentity(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	job := Job{ID: "child", Kind: "child", State: StateDone, Body: []byte(`{"result":"retained"}`)}
	created, err := s.WriteIfAbsent(job)
	if err != nil || !created {
		t.Fatalf("initial create = %v, %v", created, err)
	}
	if err = s.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	before, archived, err := s.ReadRetained(job.ID)
	if err != nil || !archived {
		t.Fatalf("read archived identity: archived=%v, %v", archived, err)
	}
	changed := job
	changed.Body = []byte(`{"result":"replacement"}`)
	created, err = s.WriteIfAbsent(changed)
	if err != nil || created {
		t.Fatalf("archived identity was replaced: %v, %v", created, err)
	}
	got, archived, err := s.ReadRetained(job.ID)
	if err != nil || !archived || string(got.Body) != string(before.Body) {
		t.Fatalf("archived evidence changed: %+v, archived=%v, %v", got, archived, err)
	}
	if err = s.DeleteIfUnchanged(got, "operator"); err != nil {
		t.Fatal(err)
	}
	if created, err = s.WriteIfAbsent(changed); err == nil || created {
		t.Fatalf("deleted identity was recreated: %v, %v", created, err)
	}
}

func TestWriteIfAbsentConcurrentCreators(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	start := make(chan struct{})
	created := make(chan bool, 2)
	errs := make(chan error, 2)
	for _, title := range []string{"first", "second"} {
		go func(title string) {
			<-start
			made, err := s.WriteIfAbsent(Job{ID: "one", Kind: "child", State: StateDone, Title: title})
			created <- made
			errs <- err
		}(title)
	}
	close(start)
	a, b := <-created, <-created
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatalf("concurrent creates = %v, %v; exactly one must win", a, b)
	}
	if _, _, err := s.ReadRetained("one"); err != nil {
		t.Fatal(err)
	}
}
