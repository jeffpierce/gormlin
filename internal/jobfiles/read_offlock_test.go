package jobfiles

import (
	"errors"
	"os"
	"path/filepath"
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

// The certificate must cover the open, not only the placement. This read places cmd-5 in its active folder, then a
// real archive move begins and renames the envelope away, so the open fails with NotExist while the job sits in the
// archive. A certificate taken between the placement and the open calls that failure still and reports the job
// missing (gormlin_bugs:350); one taken after the open sees the move and looks again.
func TestAMoveBetweenPlacementAndOpenIsNotAMissingJob(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "cmd-5", Kind: "command", State: StateDone, Title: "filed"}); err != nil {
		t.Fatal(err)
	}
	moved, moveErr := false, error(nil)
	placementLookHook = func() { // the first look's placement found cmd-5 active; file it before the open
		if moved {
			return
		}
		moved = true
		moveErr = s.Archive("cmd-5")
	}
	defer func() { placementLookHook = nil }()
	job, archived, err := s.ReadRetained("cmd-5")
	if !moved {
		t.Fatal("the move never ran: the test did not enter the placement-to-open window")
	}
	if moveErr != nil {
		t.Fatalf("the move in the placement-to-open window failed: %v", moveErr)
	}
	if err != nil || !archived || job.Title != "filed" {
		t.Fatalf("ReadRetained across a move between placement and open: %+v archived=%v err=%v", job, archived, err)
	}
}

// The sidecar read places the sidecar from the job's envelope, off the jobs-home mutex too (sidecar_read.go), so the
// same rule holds there: an envelope it cannot find while a move is running is the move's gap, not a missing job.
func TestSidecarReadWithholdsAMissingEnvelopeWhileAPlacementIsMoving(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "cmd-6", Kind: "command", State: StateDone, Title: "moving sidecar"}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSidecar("cmd-6", ReviewExt, map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	active, err := files.Path(EnvelopePath("command", "cmd-6", false))
	if err != nil {
		t.Fatal(err)
	}
	s.beginPlacementMove("cmd-6")             // a mover is renaming cmd-6's files and has not published "still"
	if err := os.Remove(active); err != nil { // the gap between the mover's two renames
		t.Fatal(err)
	}
	var review map[string]int
	if err := s.ReadSidecar("cmd-6", ReviewExt, &review); !errors.Is(err, ErrPlacementKeptMoving) {
		t.Fatalf("ReadSidecar during an unsettled move: %v, want ErrPlacementKeptMoving", err)
	}
	s.endPlacementMove("cmd-6")
	if err := s.ReadSidecar("cmd-6", ReviewExt, &review); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadSidecar after the move settled: %v, want os.ErrNotExist", err)
	}
}

// A move that has not settled is never reported as a missing job or as two copies: while a mover has the job's
// placement marked moving, both answers are withheld and the read says the placement kept changing
// (placement_generation.go). Once the move publishes "still", the very same look is the answer.
func TestReadsWithholdAnswersWhileAPlacementIsMoving(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err := s.Write(Job{ID: "cmd-3", Kind: "command", State: StateDone, Title: "gone"}); err != nil {
		t.Fatal(err)
	}
	s.beginPlacementMove("cmd-3") // a mover is renaming cmd-3's files and has not published "still"
	active, err := files.Path(EnvelopePath("command", "cmd-3", false))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(active); err != nil { // the gap between the mover's two renames
		t.Fatal(err)
	}
	if _, _, err := s.ReadRetained("cmd-3"); !errors.Is(err, ErrPlacementKeptMoving) {
		t.Fatalf("ReadRetained during an unsettled move: %v, want ErrPlacementKeptMoving", err)
	}
	if _, _, err := s.ReadRetainedKindExact("command", "cmd-3"); !errors.Is(err, ErrPlacementKeptMoving) {
		t.Fatalf("ReadRetainedKindExact during an unsettled move: %v, want ErrPlacementKeptMoving", err)
	}
	s.endPlacementMove("cmd-3")
	if _, _, err := s.ReadRetained("cmd-3"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadRetained after the move settled: %v, want os.ErrNotExist", err)
	}

	// Two copies are the same rule: one that appears while a move is in flight is the move, not a conflict.
	if err := s.Write(Job{ID: "cmd-4", Kind: "command", State: StateDone, Title: "copied"}); err != nil {
		t.Fatal(err)
	}
	active, err = files.Path(EnvelopePath("command", "cmd-4", false))
	if err != nil {
		t.Fatal(err)
	}
	flat, err := files.Path(EnvelopePath("command", "cmd-4", true))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(flat), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(active)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(flat, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s.beginPlacementMove("cmd-4")
	if _, _, err := s.ReadRetained("cmd-4"); !errors.Is(err, ErrPlacementKeptMoving) {
		t.Fatalf("ReadRetained over two copies mid-move: %v, want ErrPlacementKeptMoving", err)
	}
	s.endPlacementMove("cmd-4")
	if _, _, err := s.ReadRetained("cmd-4"); !errors.Is(err, errConflictingCopies) {
		t.Fatalf("ReadRetained over two copies after the move settled: %v, want conflicting copies", err)
	}
}
