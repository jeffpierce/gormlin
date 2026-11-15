package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// This exercises the public owner path, including the peer wrapper's Sync and
// two genuine replacement writes that restore the original bytes (ABA).
func TestPinnedReplacementPeerSyncRejectsABA(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	filesA, err := filestore.New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	filesB, err := filestore.New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(filesA, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(filesB, nil)
	if err != nil {
		_ = a.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := a.Close(); err != nil {
			t.Errorf("close first store: %v", err)
		}
		if err := b.Close(); err != nil {
			t.Errorf("close peer store: %v", err)
		}
	})
	if !a.SameAuthority(b) {
		t.Fatal("same-root stores did not share authority")
	}
	if err = a.Write(Job{ID: "one", Kind: "synthetic", State: StateDone, Title: "before"}); err != nil {
		t.Fatal(err)
	}
	before, _, err := a.ReadRetained("one")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := a.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	next := before
	next.Title = "attempt"
	next = PrepareActiveReplacement(next)
	var notify func()
	matched, attempted, err := a.ReplaceActiveIfUnchangedPinned(ctx, before, next, pin, &notify)
	if notify != nil {
		notify()
	}
	if err != nil || !matched || !attempted || notify == nil {
		t.Fatalf("pinned replacement: matched=%v attempted=%v err=%v", matched, attempted, err)
	}
	confirmed, err := b.ConfirmActiveReplacement(ctx, next)
	if err != nil || !confirmed {
		t.Fatalf("peer sync: confirmed=%v err=%v", confirmed, err)
	}
	release, err := pin.TryCommit(ctx)
	if err != nil {
		t.Fatalf("unchanged attempt could not finalize: %v", err)
	}
	release()

	changed := make(chan error, 1)
	go func() {
		current, archived, err := b.ReadRetained("one")
		if err != nil || archived {
			changed <- fmt.Errorf("read attempt: archived=%v err=%v", archived, err)
			return
		}
		nextOther := current
		nextOther.Title = "intervening"
		nextOther = PrepareActiveReplacement(nextOther)
		matched, _, notify, err := b.ReplaceActiveIfUnchangedDeferred(ctx, current, nextOther)
		if notify != nil {
			notify()
		}
		if err != nil || !matched {
			changed <- fmt.Errorf("intervening replacement: matched=%v err=%v", matched, err)
			return
		}
		current, archived, err = b.ReadRetained("one")
		if err != nil || archived {
			changed <- fmt.Errorf("read intervening: archived=%v err=%v", archived, err)
			return
		}
		matched, _, notify, err = b.ReplaceActiveIfUnchangedDeferred(ctx, current, next)
		if notify != nil {
			notify()
		}
		if err != nil || !matched {
			changed <- fmt.Errorf("restore exact attempt: matched=%v err=%v", matched, err)
			return
		}
		changed <- nil
	}()
	if err = <-changed; err != nil {
		t.Fatal(err)
	}
	restored, archived, err := a.ReadRetained("one")
	if err != nil || archived || !reflect.DeepEqual(restored, next) {
		t.Fatalf("exact attempt was not restored: archived=%v err=%v", archived, err)
	}
	if release, err = pin.TryCommit(ctx); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		if release != nil {
			release()
		}
		t.Fatalf("ABA was not rejected: %v", err)
	}
}
