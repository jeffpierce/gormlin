package objects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPutCheckedRefusesAfterStagingWithoutPublishing(t *testing.T) {
	store := Store{Root: t.TempDir()}
	ctx := context.Background()
	data := []byte("test screenshot bytes")
	refusal := errors.New("capture permission changed")
	var staged bool
	_, _, err := store.PutChecked(ctx, data, "image/png", func() error {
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
	}, nil)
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
	if got, _, err := store.PutChecked(ctx, data, "image/png", func() error { return refusal }, nil); got != (Ref{}) || !errors.Is(err, refusal) {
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

func TestPutCheckedLateRefusalOnlyRollsBackThisPublication(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "already shared"}[shared], func(t *testing.T) {
			store := Store{Root: t.TempDir()}
			ctx := context.Background()
			data := []byte("fixture screenshot")
			want := errors.New("capture permission changed before return")
			if shared {
				if _, err := store.Put(ctx, data, "image/png"); err != nil {
					t.Fatal(err)
				}
			}
			var path string
			ref, created, err := store.PutChecked(ctx, data, "image/png", nil, func(r Ref) error {
				var e error
				path, e = store.Path(r)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = os.Stat(path); e != nil {
					t.Fatal(e)
				}
				return want
			})
			if !errors.Is(err, want) || ref != (Ref{}) || created == shared {
				t.Fatalf("ref=%+v created=%v err=%v", ref, created, err)
			}
			got, err := os.ReadFile(path)
			if shared {
				if err != nil || string(got) != string(data) {
					t.Fatalf("shared object changed: %q %v", got, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused object survived: %q %v", got, err)
			}
		})
	}
}

func TestPutCheckedConcurrentPublisherDoesNotDedupToRefusedObject(t *testing.T) {
	ctx := context.Background()
	store := Store{Root: t.TempDir()}
	data := []byte("concurrent publication fixture")
	ready, release := make(chan struct{}), make(chan struct{})
	refused := errors.New("access changed")
	ended := make(chan error, 1)
	go func() {
		_, _, err := store.PutChecked(ctx, data, "image/png", nil, func(Ref) error {
			close(ready)
			<-release
			return refused
		})
		ended <- err
	}()
	<-ready
	type result struct {
		ref Ref
		err error
	}
	streamed := make(chan result, 1)
	go func() {
		ref, err := store.PutReader(ctx, strings.NewReader(string(data)), "image/png")
		streamed <- result{ref, err}
	}()
	select {
	case <-streamed:
		close(release)
		<-ended
		t.Fatal("streaming publisher could share the object before its late decision")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-ended; !errors.Is(err, refused) {
		t.Fatal(err)
	}
	out := <-streamed
	if out.err != nil {
		t.Fatal(out.err)
	}
	path, err := store.Path(out.ref)
	if err != nil {
		t.Fatal(err)
	}
	if bytes, err := os.ReadFile(path); err != nil || string(bytes) != string(data) {
		t.Fatalf("legitimate publisher lost its blob: %q %v", bytes, err)
	}
}
