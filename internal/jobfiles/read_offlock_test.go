package jobfiles

import (
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// Jeff, 2026-11-29: 'reads waiting on a mutex is a smell, only writes should'. Every exact read returns while another
// holder has the jobs-home mutex, which a read that took it could not.
func TestExactReadsDoNotWaitOnTheJobsHomeMutex(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "cmd-1", Kind: "command", State: StateDone, Title: "go vet"}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSidecar("cmd-1", ReviewExt, map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock() // a writer is in the middle of something
	done := make(chan error, 1)
	go func() {
		if job, archived, err := s.ReadRetained("cmd-1"); err != nil || archived || job.Title != "go vet" {
			done <- err
			return
		}
		if _, err := s.Read("cmd-1"); err != nil {
			done <- err
			return
		}
		if _, _, err := s.ReadRetainedKindExact("command", "cmd-1"); err != nil {
			done <- err
			return
		}
		var review map[string]int
		done <- s.ReadSidecar("cmd-1", ReviewExt, &review)
	}()
	select {
	case err := <-done:
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		s.mu.Unlock()
		t.Fatal("an exact read waited for the jobs-home mutex")
	}
}

// A job archived and restored over and over while it is read: every read finds it, whole, in one of its homes. The
// reader's handle shares delete, so no move fails against it either.
func TestExactReadsFindAJobThatIsBeingMoved(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "cmd-2", Kind: "command", State: StateDone, Title: "moving"}); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var moves sync.WaitGroup
	moveErrs := make(chan error, 1)
	moves.Add(1)
	go func() {
		defer moves.Done()
		for i := 0; i < 150; i++ {
			if err := s.Archive("cmd-2"); err != nil {
				moveErrs <- err
				return
			}
			if err := s.Unarchive("cmd-2"); err != nil {
				moveErrs <- err
				return
			}
		}
		close(stop)
	}()
	reads := 0
	for done := false; !done; {
		select {
		case <-stop:
			done = true
		case err := <-moveErrs:
			t.Fatalf("a move failed against a reader: %v", err)
		default:
		}
		if job, _, err := s.ReadRetained("cmd-2"); err != nil || job.Title != "moving" {
			t.Fatalf("ReadRetained during moves, read %d: %+v %v", reads, job, err)
		}
		if job, _, err := s.ReadRetainedKindExact("command", "cmd-2"); err != nil || job.Title != "moving" {
			t.Fatalf("ReadRetainedKindExact during moves, read %d: %+v %v", reads, job, err)
		}
		reads++
	}
	moves.Wait()
	select {
	case err := <-moveErrs:
		t.Fatalf("a move failed against a reader: %v", err)
	default:
	}
	t.Logf("%d reads of each kind during 300 moves, none failed", reads)
}
