package jobfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func newFinalizationStore(t *testing.T) *Store {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close jobs store: %v", err)
		}
	})
	return store
}

func TestFinalizationRejectsRealWriteAndReleasesWatch(t *testing.T) {
	s := newFinalizationStore(t)
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Write(Job{ID: "one", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("write did not invalidate observation: %v", err)
	}
	pin.Close()
	pin.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.finalization) != 0 {
		t.Fatal("closed observation was retained")
	}
}

func TestFinalizationTryGuardBusyCancellationAndClose(t *testing.T) {
	s := newFinalizationStore(t)
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	pin.mu.Lock()
	if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationBusy) || release != nil {
		pin.mu.Unlock()
		t.Fatalf("contended observation did not report busy: %v", err)
	}
	pin.mu.Unlock()
	s.mu.Lock()
	if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationBusy) || release != nil {
		s.mu.Unlock()
		t.Fatalf("locked guard did not report busy: %v", err)
	}
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if release, err := pin.TryCommit(ctx); !errors.Is(err, context.Canceled) || release != nil {
		t.Fatalf("canceled guard: %v", err)
	}
	release, err := pin.TryCommit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.mu.TryLock() {
		s.mu.Unlock()
		release()
		t.Fatal("projection guard did not exclude mutations")
	}
	// Close while a guard is active must not wait or leak the observation.
	pin.Close()
	release()
	release()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.finalization) != 0 {
		t.Fatal("guarded close retained the observation")
	}
}

func TestFinalizationMultiplePinsAndRevisionExhaustion(t *testing.T) {
	s := newFinalizationStore(t)
	a, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.finalization["one"].revision = ^uint64(0)
	s.noteFinalizationMutationLocked("one")
	s.mu.Unlock()
	for _, pin := range []*FinalizationPin{a, b} {
		if release, err := pin.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationChanged) || release != nil {
			t.Fatalf("exhaustion accepted: %v", err)
		}
		pin.Close()
	}
	if pin, err := s.BeginFinalization("one"); err != nil {
		t.Fatal(err)
	} else {
		pin.Close()
	}
}

func TestFinalizationOriginalAttemptAndSubsequentABA(t *testing.T) {
	s := newFinalizationStore(t)
	initial := Job{ID: "one", Kind: "synthetic", State: StateDone, Title: "original"}
	if err := s.Write(initial); err != nil {
		t.Fatal(err)
	}
	owner, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	other, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err = owner.lockAttempt(context.Background(), s, "one"); err != nil {
		t.Fatal(err)
	}
	if err = owner.advanceAttemptLocked(s); err != nil {
		owner.unlockAttempt(s)
		t.Fatal(err)
	}
	owner.unlockAttempt(s)
	if err = owner.lockAttempt(context.Background(), s, "one"); !errors.Is(err, ErrFinalizationChanged) {
		if err == nil {
			owner.unlockAttempt(s)
		}
		t.Fatalf("uncertain attempt was allowed to run again: %v", err)
	}
	if release, err := other.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("peer observation not invalidated: %v", err)
	}
	if release, err := owner.TryCommit(context.Background()); err != nil {
		t.Fatalf("own attempt invalidated its owner: %v", err)
	} else {
		release()
	}
	intervening := initial
	intervening.Title = "changed"
	if err = s.Write(intervening); err != nil {
		t.Fatal(err)
	}
	if err = s.Write(initial); err != nil {
		t.Fatal(err)
	}
	if release, err := owner.TryCommit(context.Background()); !errors.Is(err, ErrFinalizationChanged) || release != nil {
		t.Fatalf("intervening ABA not detected: %v", err)
	}
}

func TestFinalizationAttemptRejectsWrongStoreOrBusy(t *testing.T) {
	s := newFinalizationStore(t)
	other := newFinalizationStore(t)
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if err = pin.lockAttempt(context.Background(), other, "one"); !errors.Is(err, ErrFinalizationChanged) {
		t.Fatalf("wrong root accepted: %v", err)
	}
	s.mu.Lock()
	err = pin.lockAttempt(context.Background(), s, "one")
	s.mu.Unlock()
	if !errors.Is(err, ErrFinalizationBusy) {
		t.Fatalf("contended attempt: %v", err)
	}
}

func TestRootAuthoritySharedRetentionAndSubscribers(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := acquireRoot(files)
	if err != nil {
		t.Fatal(err)
	}
	second, err := acquireRoot(files)
	if err != nil {
		releaseRoot(first)
		t.Fatal(err)
	}
	if first != second || first.generation == "" {
		t.Fatal("same root was not shared")
	}
	if !retainRoot(first) {
		t.Fatal("could not retain outstanding owner hold")
	}
	var a, b stateSinkRef
	first.attachSink(&a)
	second.attachSink(&b)
	if len(first.sinkSnapshot()) != 2 {
		t.Fatal("independent subscribers were not retained")
	}
	first.detachSink(&a)
	if got := second.sinkSnapshot(); len(got) != 1 || got[0] != &b {
		t.Fatal("detaching one subscriber removed another")
	}
	releaseRoot(first)
	releaseRoot(second)
	third, err := acquireRoot(files)
	if err != nil {
		releaseRoot(first)
		t.Fatal(err)
	}
	if third != first {
		t.Fatal("outstanding hold lost its root authority")
	}
	first.detachSink(&b)
	releaseRoot(first) // unresolved hold
	releaseRoot(third)
	rootAuthorities.Lock()
	_, exists := rootAuthorities.byKey[first.key]
	rootAuthorities.Unlock()
	if exists {
		t.Fatal("quiescent authority was retained")
	}
}

func TestRootAuthorityRejectsRecreatedBoundDirectory(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "profile")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := acquireRoot(files)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseRoot(authority)
	if err = os.Rename(root, filepath.Join(base, "previous")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if unexpected, err := acquireRoot(files); err == nil {
		releaseRoot(unexpected)
		t.Fatal("recreated directory reused live authority")
	}
}

func TestFinalizationPinRetainsAuthorityAfterWrapperClose(t *testing.T) {
	s := newFinalizationStore(t)
	pin, err := s.BeginFinalization("one")
	if err != nil {
		t.Fatal(err)
	}
	generation := s.AuthorityID()
	files := s.files
	if err = s.Close(); err != nil {
		t.Fatalf("pin should retain the root independently of its wrapper: %v", err)
	}
	other, err := Open(files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if other.AuthorityID() != generation {
		t.Fatal("pin did not preserve authority generation")
	}
	if release, err := pin.TryCommit(context.Background()); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	pin.Close()
	if _, err = s.BeginFinalization("one"); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("closed wrapper accepted a pin: %v", err)
	}
}
