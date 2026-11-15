package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestSidecarMutationFencesFinalizationAndDirectDeletion(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	a := New(files, nil)
	defer a.Close()
	b := New(files, nil)
	defer b.Close()
	if err = a.Write(Job{ID: "job", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	job, _, err := a.ReadRetained("job")
	if err != nil {
		t.Fatal(err)
	}
	before, err := a.BeginFinalization("job")
	if err != nil {
		t.Fatal(err)
	}
	defer before.Close()
	verification, err := a.BeginDeleteVerification("job")
	if err != nil {
		t.Fatal(err)
	}
	defer verification.Cancel()
	rel, finish, err := b.BeginSidecarMutation(ctx, "job", LogExt)
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	if err = files.AppendJSONL(rel, map[string]string{"payload": "synthetic"}); err != nil {
		t.Fatal(err)
	}
	if release, err := before.TryCommit(ctx); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("start did not invalidate prior pin: %v", err)
	}
	during, err := a.BeginFinalization("job")
	if err != nil {
		t.Fatal(err)
	}
	defer during.Close()
	if release, err := during.TryCommit(ctx); !errors.Is(err, ErrFinalizationBusy) || release != nil {
		t.Fatalf("active mutation was not held: %v", err)
	}
	if err = a.Delete("job", "fixture"); err == nil {
		t.Fatal("direct delete ignored active owner")
	}
	if err = a.DeleteIfUnchanged(job, "fixture"); err == nil {
		t.Fatal("compare delete ignored active owner")
	}
	if notify, err := verification.Commit(job, "fixture"); err == nil || notify != nil {
		t.Fatalf("verified delete ignored active owner: %v", err)
	}
	otherDone := make(chan error, 1)
	go func() { otherDone <- a.Write(Job{ID: "other", Kind: "synthetic", State: StateDone}) }()
	select {
	case err = <-otherDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sidecar mutation held the global Jobs mutex")
	}
	finish()
	finish()
	if release, err := during.TryCommit(ctx); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("end did not invalidate in-flight pin: %v", err)
	}
	if err = a.DeleteIfUnchanged(job, "fixture"); err != nil {
		t.Fatalf("settled owner still blocked delete: %v", err)
	}
}

func TestSidecarMutationCancellationAndPanicRelease(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	defer store.Close()
	if err = store.Write(Job{ID: "job", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, finish, err := store.BeginSidecarMutation(ctx, "job", LogExt); !errors.Is(err, context.Canceled) || finish != nil {
		t.Fatalf("canceled admission: %v", err)
	}
	_, finish, err := store.BeginSidecarMutation(context.Background(), "job", LogExt)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { _ = recover() }()
		defer finish()
		panic("synthetic sidecar owner panic")
	}()
	if err = store.Delete("job", "fixture"); err != nil {
		t.Fatalf("panic did not release sidecar owner: %v", err)
	}
}

func TestSidecarMutationMarksBeforeOwnerAdmissionWait(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	defer store.Close()
	if err = store.Write(Job{ID: "job", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	state := store.retainOwnerState("job")
	state.mu.Lock()
	type outcome struct {
		finish func()
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		_, finish, err := store.BeginSidecarMutation(context.Background(), "job", LogExt)
		done <- outcome{finish, err}
	}()
	deadline := time.After(5 * time.Second)
	for {
		store.mu.Lock()
		active := store.activeSidecars["job"]
		store.mu.Unlock()
		if active != 0 {
			break
		}
		select {
		case <-deadline:
			state.mu.Unlock()
			store.releaseOwnerState("job", state)
			t.Fatal("sidecar marker did not appear")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	pin, err := store.BeginFinalization("job")
	if err != nil {
		state.mu.Unlock()
		store.releaseOwnerState("job", state)
		t.Fatal(err)
	}
	defer pin.Close()
	if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationBusy) || release != nil {
		state.mu.Unlock()
		store.releaseOwnerState("job", state)
		t.Fatalf("pending owner admission was not held: %v", err)
	}
	state.mu.Unlock()
	store.releaseOwnerState("job", state)
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	result.finish()
	if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("admission end did not invalidate pin: %v", err)
	}
}
