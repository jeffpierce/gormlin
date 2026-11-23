package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// A write of another job during the preflight neither is blocked nor refuses the create.
func TestPinnedCreatePreflightAllowsPeerAndStillCreates(t *testing.T) {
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
	entered, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	inspect := func(id string) (bool, error) { close(entered); <-proceed; return s.inspectPinnedAbsent(id) }
	go func() {
		var notice func()
		created, attempted, err := s.createPinnedWithInspector(ctx, prepared, pin, &notice, inspect)
		if notice != nil {
			notice()
		}
		if err == nil && (!created || !attempted) {
			err = errors.New("create not committed after another job was written")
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
	close(proceed)
	select {
	case err = <-done:
		if err != nil {
			t.Fatalf("create after a peer write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("preflight did not finish")
	}
	if _, err = s.Read("new"); err != nil {
		t.Fatalf("created job is not there: %v", err)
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
				created, attempted, gotErr = s.createPinnedWithInspector(ctx, prepared, pin, &notify, inspect)
			}()
			if created || attempted || enteredWriter || notify != nil || s.RetainedStamp() != stamp {
				t.Fatalf("prewrite effect: %v %v %v", created, attempted, gotErr)
			}
			if mode == "cancel" && !errors.Is(gotErr, context.Canceled) {
				t.Fatalf("cancel: %v", gotErr)
			}
			s.mu.Lock()
			inFlight := len(s.writesInFlight)
			s.mu.Unlock()
			if inFlight != 0 {
				t.Fatalf("a write stayed in flight after the preflight failed: %d", inFlight)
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
	entered, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	write := s.files.WriteJSON
	s.writeJSON = func(path string, value any) error { close(entered); <-proceed; return write(path, value) }
	go func() {
		var notice func()
		created, attempted, err := s.CreateIfAbsentPinned(ctx, prepared, pin, &notice)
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
	if _, err = peer.Read("new"); !IsMissing(err) {
		t.Fatalf("a read during the write must see the file as it is on disk (absent): %v", err)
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
