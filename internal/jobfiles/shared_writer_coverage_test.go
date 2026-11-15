package jobfiles

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestFinalizationInvalidatesOnPlacementAndSidecarAttempts(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	defer store.Close()
	if err = store.Write(Job{ID: "job", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	check := func(action func() error) {
		t.Helper()
		pin, err := store.BeginFinalization("job")
		if err != nil {
			t.Fatal(err)
		}
		defer pin.Close()
		if err = action(); err != nil {
			t.Fatal(err)
		}
		if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationChanged) || release != nil {
			t.Fatalf("mutation did not invalidate pin: %v", err)
		}
	}
	check(func() error { return store.WriteSidecar("job", ReviewExt, map[string]string{"value": "one"}) })
	check(func() error { return store.WithSidecarPath("job", ReviewExt, func(string) error { return nil }) })
	check(func() error { return store.Archive("job") })
	check(func() error { return store.Unarchive("job") })
	check(func() error { return store.Delete("job", "fixture") })
}

func TestCloseWaitsForDeferredWriteNotification(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	var notify func()
	if err = store.WriteDeferred(Job{ID: "job", Kind: "synthetic", State: StateDone}, &notify); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); !errors.Is(err, ErrStoreBusy) {
		t.Fatalf("pending notice was not retained: %v", err)
	}
	notify()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
}
