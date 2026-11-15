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
	if _, err := peer.Read("target"); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("target read: %v", err)
	}
	if err := peer.Write(Job{ID: "target", Kind: "dag", State: StateDone}); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("target write: %v", err)
	}
	if claim, _, _, err := peer.ClaimUncertainWrite("target"); !errors.Is(err, ErrFinalizationBusy) || claim != nil {
		t.Fatalf("in-flight claim: %v", err)
	}
	if _, _, err := peer.BeginSidecarMutation(ctx, "target", LogExt); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("target sidecar: %v", err)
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

func TestPinnedReplacementOutsideRootRetainsPostWriteFailure(t *testing.T) {
	for _, panics := range []bool{false, true} {
		name := "error"
		if panics {
			name = "panic"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := newFinalizationStore(t)
			if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone}); err != nil {
				t.Fatal(err)
			}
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
			next.Title = "written"
			next = PrepareActiveReplacement(next)
			write := s.files.WriteJSON
			s.writeJSON = func(path string, value any) error {
				if err := write(path, value); err != nil {
					return err
				}
				if panics {
					panic("post-write panic")
				}
				return errors.New("post-write error")
			}
			var notify func()
			var gotErr error
			func() {
				defer func() {
					v := recover()
					if panics && v == nil {
						t.Error("expected panic")
					}
					if !panics && v != nil {
						t.Errorf("unexpected panic: %v", v)
					}
					if notify != nil {
						notify()
					}
				}()
				_, _, gotErr = s.ReplaceActiveIfUnchangedPinned(ctx, before, next, pin, &notify)
			}()
			if !panics && gotErr == nil {
				t.Fatal("expected uncertain error")
			}
			if notify == nil {
				t.Fatal("missing notification")
			}
			claim, job, archived, err := s.TryClaimUncertainWriteForPin(ctx, "target", pin)
			if err != nil || archived || job.Title != "written" {
				t.Fatalf("original claim: %+v %v %v", job, archived, err)
			}
			if err = claim.Sync(ctx, s); err != nil {
				t.Fatal(err)
			}
			guard, err := claim.TryCommit(ctx)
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
		})
	}
}
