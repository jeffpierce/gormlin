package homes

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type blockingJobSink struct {
	entered chan struct{}
	release chan struct{}
}

func (s blockingJobSink) Changed(seam.StateTopic, string, int64) { close(s.entered); <-s.release }

func TestSharedJobsPinnedCreateDetectsCrossWrapperABA(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	b, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if !a.Jobs.SameAuthority(b.Jobs) || a.Jobs.AuthorityID() != b.Jobs.AuthorityID() {
		t.Fatal("same root did not share authority")
	}
	stamp := a.Jobs.RetainedStamp()
	pin, err := a.Jobs.BeginFinalization("job")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	prepared := jobfiles.PrepareAbsentJob(jobfiles.Job{ID: "job", Kind: "synthetic", State: jobfiles.StateDone, Body: []byte(`{"result":"original"}`)})
	var notify func()
	created, attempted, err := a.Jobs.CreateIfAbsentAtStampPinned(ctx, stamp, prepared, pin, &notify)
	if notify != nil {
		notify()
	}
	if err != nil || !created || !attempted {
		t.Fatalf("pinned create: %v %v %v", created, attempted, err)
	}
	confirmed, err := b.Jobs.ConfirmActiveReplacement(ctx, prepared)
	if err != nil || !confirmed {
		t.Fatalf("exact sync: %v %v", confirmed, err)
	}
	release, err := pin.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	current, _, err := b.Jobs.ReadRetained("job")
	if err != nil {
		t.Fatal(err)
	}
	changed := current
	changed.Title = "intervening"
	if err = b.Jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	current, _, err = b.Jobs.ReadRetained("job")
	if err != nil {
		t.Fatal(err)
	}
	matched, _, notify, err := b.Jobs.ReplaceActiveIfUnchangedDeferred(ctx, current, prepared)
	if notify != nil {
		notify()
	}
	if err != nil || !matched {
		t.Fatalf("restore original: %v %v", matched, err)
	}
	if release, err = pin.TryCommit(ctx); !errors.Is(err, jobfiles.ErrFinalizationChanged) || release != nil {
		t.Fatalf("ABA was accepted: %v", err)
	}
}

func TestSharedJobsCloseRetainsPendingAndRejectsOldWrapper(t *testing.T) {
	root := t.TempDir()
	a, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	gen := a.Jobs.AuthorityID()
	hold, err := a.Jobs.RetainAuthority()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	if a.Jobs.AuthorityID() != "" {
		t.Fatal("closed wrapper remained open")
	}
	if err = a.Jobs.Write(jobfiles.Job{ID: "old", Kind: "synthetic", State: jobfiles.StateDone}); !errors.Is(err, jobfiles.ErrStoreClosed) {
		t.Fatalf("closed write: %v", err)
	}
	b, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Jobs.AuthorityID() != gen || !a.Jobs.SameAuthority(b.Jobs) {
		t.Fatal("pending authority was not retained")
	}
	hold()
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Jobs.AuthorityID() == gen {
		t.Fatal("quiescent authority was not released")
	}
}

func TestSharedJobsListDoesNotExposeCachedBody(t *testing.T) {
	root := t.TempDir()
	a, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err = a.Jobs.Write(jobfiles.Job{ID: "job", Kind: "synthetic", State: jobfiles.StateDone, Body: []byte(`{"ok":true}`)}); err != nil {
		t.Fatal(err)
	}
	rows, err := a.Jobs.List("")
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: %v", err)
	}
	rows[0].Body[0] = 'x'
	again, err := b.Jobs.List("")
	if err != nil || len(again) != 1 || again[0].Body[0] != '{' {
		t.Fatalf("caller mutated shared cache: %+v %v", again, err)
	}
}

func TestSharedJobsCloseRefusesInflightSubscriber(t *testing.T) {
	root := t.TempDir()
	a, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	sink := blockingJobSink{entered: make(chan struct{}), release: make(chan struct{})}
	a.Jobs.SetStateChangeSink(sink)
	done := make(chan error, 1)
	go func() { done <- b.Jobs.Write(jobfiles.Job{ID: "job", Kind: "synthetic", State: jobfiles.StateDone}) }()
	<-sink.entered
	if err = a.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		close(sink.release)
		t.Fatalf("inflight subscriber close: %v", err)
	}
	close(sink.release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
}
