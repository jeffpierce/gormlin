package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestPinnedCreatePreflightAllowsPeerAndRechecksStamp(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	files, err := filestore.New(s.files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := New(files, nil)
	defer peer.Close()
	pin, err := s.BeginFinalization("new")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	prepared := PrepareAbsentJob(Job{ID: "new", Kind: "dag", State: StateDone})
	stamp := s.RetainedStamp()
	entered, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	inspect := func(id string) (bool, error) { close(entered); <-proceed; return s.inspectPinnedAbsent(id) }
	go func() {
		var notice func()
		created, attempted, err := s.createPinnedWithInspector(ctx, stamp, prepared, pin, &notice, inspect)
		if notice != nil {
			notice()
		}
		if created || attempted {
			err = errors.New("stale create entered writer")
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("preflight did not enter")
	}
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	if err = peer.Write(Job{ID: "other", Kind: "dag", State: StateDone}); err != nil {
		t.Fatalf("other write blocked: %v", err)
	}
	if err = peer.Write(Job{ID: "new", Kind: "dag", State: StateDone}); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("same ID write: %v", err)
	}
	if claim, _, _, err := peer.ClaimUncertainWrite("new"); !errors.Is(err, ErrFinalizationBusy) || claim != nil {
		t.Fatalf("claim during preflight: %v", err)
	}
	close(proceed)
	select {
	case err = <-done:
		if !errors.Is(err, ErrRetainedChanged) {
			t.Fatalf("stamp recheck: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("preflight did not finish")
	}
	if claim, _, _, err := peer.ClaimUncertainWrite("new"); !errors.Is(err, ErrNoUncertainWrite) || claim != nil {
		t.Fatalf("no-effect marker retained: %v", err)
	}
	var notify func()
	created, attempted, err := s.CreateIfAbsentAtStampPinned(ctx, s.RetainedStamp(), prepared, pin, &notify)
	if notify != nil {
		notify()
	}
	if err != nil || !created || !attempted {
		t.Fatalf("retry: %v %v %v", created, attempted, err)
	}
}

func TestPinnedCreatePreflightCancelAndPanicHaveNoEffect(t *testing.T) {
	for _, mode := range []string{"cancel", "panic"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := newFinalizationStore(t)
			pin, err := s.BeginFinalization("new")
			if err != nil {
				t.Fatal(err)
			}
			defer pin.Close()
			prepared := PrepareAbsentJob(Job{ID: "new", Kind: "dag", State: StateDone})
			stamp := s.RetainedStamp()
			enteredWriter := false
			s.writeJSON = func(string, any) error { enteredWriter = true; return errors.New("unexpected writer") }
			inspect := func(string) (bool, error) {
				if mode == "panic" {
					panic("preflight panic")
				}
				cancel()
				return false, nil
			}
			var notify func()
			var created, attempted bool
			var gotErr error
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
				created, attempted, gotErr = s.createPinnedWithInspector(ctx, stamp, prepared, pin, &notify, inspect)
			}()
			if created || attempted || enteredWriter || notify != nil || s.RetainedStamp() != stamp {
				t.Fatalf("prewrite effect: %v %v %v", created, attempted, gotErr)
			}
			if mode == "cancel" && !errors.Is(gotErr, context.Canceled) {
				t.Fatalf("cancel: %v", gotErr)
			}
			if claim, _, _, err := s.ClaimUncertainWrite("new"); !errors.Is(err, ErrNoUncertainWrite) || claim != nil {
				t.Fatalf("marker remained: %v", err)
			}
		})
	}
}

func TestPinnedCreateWriterLetsOtherJobProgress(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	files, err := filestore.New(s.files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := New(files, nil)
	defer peer.Close()
	pin, err := s.BeginFinalization("new")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	prepared := PrepareAbsentJob(Job{ID: "new", Kind: "dag", State: StateDone})
	stamp := s.RetainedStamp()
	entered, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	write := s.files.WriteJSON
	s.writeJSON = func(path string, value any) error { close(entered); <-proceed; return write(path, value) }
	go func() {
		var notice func()
		created, attempted, err := s.CreateIfAbsentAtStampPinned(ctx, stamp, prepared, pin, &notice)
		if notice != nil {
			notice()
		}
		if err == nil && (!created || !attempted) {
			err = errors.New("create not committed")
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not enter")
	}
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	if err = peer.Write(Job{ID: "other", Kind: "dag", State: StateDone}); err != nil {
		t.Fatalf("unrelated write: %v", err)
	}
	if _, err = peer.Read("new"); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("new read: %v", err)
	}
	if claim, _, _, err := peer.ClaimUncertainWrite("new"); !errors.Is(err, ErrFinalizationBusy) || claim != nil {
		t.Fatalf("in-flight claim: %v", err)
	}
	close(proceed)
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("create did not finish")
	}
	if got, _, err := peer.ReadRetained("new"); err != nil || got.ID != "new" {
		t.Fatalf("created: %+v %v", got, err)
	}
}
