package objects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPutCheckedRefusesAfterStagingWithoutPublishing(t *testing.T) {
	store := Store{Root: t.TempDir()}
	ctx := context.Background()
	data := []byte("test screenshot bytes")
	refusal := errors.New("capture permission changed")
	var staged bool
	_, err := store.PutChecked(ctx, data, "image/png", func() error {
		err := filepath.WalkDir(store.Root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if matched, _ := filepath.Match(".pending-*", entry.Name()); !matched {
				t.Fatalf("object published before final check: %s", path)
			}
			staged = true
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return refusal
	})
	if !errors.Is(err, refusal) || !staged {
		t.Fatalf("want staged and refused, got staged=%v error=%v", staged, err)
	}
	if err := filepath.WalkDir(store.Root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			t.Fatalf("refused capture left bytes at %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A different caller can publish the same bytes; a denied dedup hit must
	// not return that reference or delete the first caller's valid object.
	ref, err := store.Put(ctx, data, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.PutChecked(ctx, data, "image/png", func() error { return refusal }); got != (Ref{}) || !errors.Is(err, refusal) {
		t.Fatalf("dedup refusal: %+v / %v", got, err)
	}
	path, err := store.Path(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(data) {
		t.Fatalf("dedup refusal changed original bytes: %q / %v", got, err)
	}
}
