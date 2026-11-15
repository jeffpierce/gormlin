package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestPinnedPreimageReadLetsOtherJobProgress(t *testing.T) {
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
	done := make(chan error, 1)
	read := func(path string, v any) error { close(entered); <-proceed; return s.files.ReadJSON(path, v) }
	go func() {
		var notify func()
		matched, attempted, err := s.replaceRetainedPinnedWithReader(ctx, before, next, false, pin, &notify, read, nil)
		if notify != nil {
			notify()
		}
		if err == nil && (!matched || !attempted) {
			err = errors.New("replacement not committed")
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("read did not enter")
	}
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	if _, err = peer.Read("other"); err != nil {
		t.Fatalf("unrelated read: %v", err)
	}
	if err = peer.Write(Job{ID: "other", Kind: "dag", State: StateDone, Title: "peer"}); err != nil {
		t.Fatalf("unrelated write: %v", err)
	}
	if _, err = peer.Read("target"); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("target read: %v", err)
	}
	if err = peer.Write(Job{ID: "target", Kind: "dag", State: StateDone}); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("target write: %v", err)
	}
	if claim, _, _, err := peer.ClaimUncertainWrite("target"); !errors.Is(err, ErrFinalizationBusy) || claim != nil {
		t.Fatalf("prewrite claim: %v", err)
	}
	if _, _, err = peer.BeginSidecarMutation(ctx, "target", LogExt); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("sidecar: %v", err)
	}
	if err = peer.Archive("target"); err == nil {
		t.Fatal("archive succeeded during preimage")
	}
	close(proceed)
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("replacement did not finish")
	}
	got, _, err := peer.ReadRetained("target")
	if err != nil || got.Title != "updated" {
		t.Fatalf("result: %+v %v", got, err)
	}
}

func TestPinnedPreimageFailureNeverEntersWriter(t *testing.T) {
	for _, mode := range []string{"mismatch", "cancel", "panic"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := newFinalizationStore(t)
			if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone}); err != nil {
				t.Fatal(err)
			}
			before, _, err := s.ReadRetained("target")
			if err != nil {
				t.Fatal(err)
			}
			expected := before
			if mode == "mismatch" {
				expected.Title = "stale"
			}
			pin, err := s.BeginFinalization("target")
			if err != nil {
				t.Fatal(err)
			}
			defer pin.Close()
			next := before
			next.Title = "replacement"
			next = PrepareActiveReplacement(next)
			stamp := s.RetainedStamp()
			enteredWriter := false
			s.writeJSON = func(string, any) error { enteredWriter = true; return errors.New("unexpected writer") }
			read := func(path string, v any) error {
				if mode == "panic" {
					panic("preimage panic")
				}
				err := s.files.ReadJSON(path, v)
				if mode == "cancel" {
					cancel()
				}
				return err
			}
			var notify func()
			var matched, attempted bool
			var result error
			func() {
				defer func() {
					v := recover()
					if mode == "panic" && v == nil {
						t.Error("missing panic")
					}
					if mode != "panic" && v != nil {
						t.Errorf("unexpected panic: %v", v)
					}
				}()
				matched, attempted, result = s.replaceRetainedPinnedWithReader(ctx, expected, next, false, pin, &notify, read, nil)
			}()
			if matched || attempted || enteredWriter || notify != nil {
				t.Fatalf("unexpected writer effect: %v %v %v", matched, attempted, result)
			}
			if mode == "cancel" && !errors.Is(result, context.Canceled) {
				t.Fatalf("cancel: %v", result)
			}
			if mode == "mismatch" && result != nil {
				t.Fatalf("mismatch: %v", result)
			}
			if s.RetainedStamp() != stamp {
				t.Fatal("no-effect preimage changed stamp")
			}
			if claim, _, _, err := s.ClaimUncertainWrite("target"); !errors.Is(err, ErrNoUncertainWrite) || claim != nil {
				t.Fatalf("prewrite marker remained: %v", err)
			}
			got, _, err := s.ReadRetained("target")
			if err != nil || got.Title != before.Title {
				t.Fatalf("retained evidence: %+v %v", got, err)
			}
			release, err := pin.TryCommit(context.Background())
			if err != nil {
				t.Fatalf("unattempted pin changed: %v", err)
			}
			release()
		})
	}
}
