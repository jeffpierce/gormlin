package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestPinnedReplacementLetsOtherJobProgressWhileWriterWaits(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	for _, id := range []string{"target", "other"} {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filestore.New(s.files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := New(files, nil)
	defer peer.Close()
	before, _, err := s.ReadRetained("target")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := s.BeginFinalization("target")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	next := before
	next.Title = "updated"
	next = PrepareActiveReplacement(next)
	entered, proceed := make(chan struct{}), make(chan struct{})
	write := s.files.WriteJSON
	s.writeJSON = func(path string, value any) error { close(entered); <-proceed; return write(path, value) }
	done := make(chan error, 1)
	go func() {
		var notify func()
		matched, attempted, err := s.ReplaceActiveIfUnchangedPinned(ctx, before, next, pin, &notify)
		if notify != nil {
			notify()
		}
		if err == nil && (!matched || !attempted) {
			err = errors.New("replacement was not committed")
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not enter")
	}
	// Always unblock the writer even when a peer assertion fails.
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	if _, err := peer.Read("other"); err != nil {
		t.Fatalf("unrelated read: %v", err)
	}
	if err := peer.Write(Job{ID: "other", Kind: "dag", State: StateDone, Title: "peer progress"}); err != nil {
		t.Fatalf("unrelated write: %v", err)
	}
	if _, err := peer.Read("target"); err != nil {
		t.Fatalf("target read: %v", err)
	}
	if err := peer.Archive("target"); err == nil {
		t.Fatal("archive succeeded during owner work")
	}
	close(proceed)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not finish")
	}
	got, _, err := peer.ReadRetained("target")
	if err != nil || got.Title != "updated" {
		t.Fatalf("replacement: %+v %v", got, err)
	}
}
