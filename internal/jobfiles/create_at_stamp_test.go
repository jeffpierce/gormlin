package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestCreateIfAbsentAtStampSerializesCompetingAdmissions(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	stamp, err := store.ScanRetained(context.Background(), func(RetainedEntry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		created, attempted bool
		err                error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var workers sync.WaitGroup
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			job := PrepareAbsentJob(Job{ID: fmt.Sprintf("job-%d", i), Kind: "synthetic", State: StateRunning})
			<-start
			created, attempted, err := store.CreateIfAbsentAtStamp(context.Background(), stamp, job)
			results <- result{created, attempted, err}
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	var successes, stale int
	for result := range results {
		if result.created && result.attempted && result.err == nil {
			successes++
			continue
		}
		if !result.created && !result.attempted && errors.Is(result.err, ErrRetainedChanged) {
			stale++
			continue
		}
		t.Fatalf("unexpected result: %+v", result)
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("successes=%d stale=%d", successes, stale)
	}
}

func TestCreateIfAbsentAtStampPreservesIdentityAndCancellation(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	stamp := store.RetainedStamp()
	job := PrepareAbsentJob(Job{ID: "one", Kind: "synthetic", State: StateDone, Body: json.RawMessage(`{"exact":true}`)})
	ctx, cancel := context.WithCancel(context.Background())
	store.mu.Lock()
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(start)
		created, attempted, err := store.CreateIfAbsentAtStamp(ctx, stamp, job)
		if created || attempted {
			done <- fmt.Errorf("cancelled admission attempted write: %v %v", created, attempted)
			return
		}
		done <- err
	}()
	<-start
	cancel()
	store.mu.Unlock()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel result: %v", err)
	}
	if store.RetainedStamp() != stamp {
		t.Fatal("cancelled admission changed stamp")
	}
	created, attempted, err := store.CreateIfAbsentAtStamp(context.Background(), stamp, job)
	if err != nil || !created || !attempted {
		t.Fatalf("create: %v %v %v", created, attempted, err)
	}
	retained, archived, err := store.ReadRetained(job.ID)
	if err != nil || archived || retained.ID != job.ID || !retained.CreatedAt.Equal(job.CreatedAt) || !retained.UpdatedAt.Equal(job.UpdatedAt) || string(retained.Body) != string(job.Body) {
		t.Fatalf("prepared identity was not retained: %+v %v", retained, err)
	}
	current := store.RetainedStamp()
	created, attempted, err = store.CreateIfAbsentAtStamp(context.Background(), current, job)
	if err != nil || created || attempted || store.RetainedStamp() != current {
		t.Fatalf("existing job overwritten: %v %v %v", created, attempted, err)
	}
}

func TestCreateIfAbsentAtStampRefusesOrphansAndReportsAttempt(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	if err = files.WriteJSON(ArchiveFolder+"/orphan"+LogExt, "preserve"); err != nil {
		t.Fatal(err)
	}
	stamp := store.RetainedStamp()
	created, attempted, err := store.CreateIfAbsentAtStamp(context.Background(), stamp, PrepareAbsentJob(Job{ID: "orphan", Kind: "synthetic", State: StateDone}))
	if err == nil || created || attempted || store.RetainedStamp() != stamp {
		t.Fatalf("orphan was not refused: %v %v %v", created, attempted, err)
	}
	bad := PrepareAbsentJob(Job{ID: "bad", Kind: "synthetic", State: StateDone, Body: json.RawMessage(`{`)})
	created, attempted, err = store.CreateIfAbsentAtStamp(context.Background(), stamp, bad)
	if err == nil || created || attempted {
		t.Fatalf("encoding failure was not classified as prewrite: %v %v %v", created, attempted, err)
	}
	if store.RetainedStamp() != stamp {
		t.Fatal("prewrite failure changed the stamp")
	}
}

func TestCreateIfAbsentAtStampNotifiesAfterUncertainWriterFailure(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	sink := &reentrantRetainedSink{store: store}
	store.SetStateChangeSink(sink)
	stamp := store.RetainedStamp()
	job := PrepareAbsentJob(Job{ID: "broken", Kind: "synthetic", State: StateDone})
	write := store.files.WriteJSON
	store.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic post-write failure")
	}
	err = localJobFinish(t, func() error {
		created, attempted, err := store.CreateIfAbsentAtStamp(context.Background(), stamp, job)
		if created || !attempted || err == nil {
			return fmt.Errorf("writer result was not qualified: %v %v %v", created, attempted, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.calls == 0 || !errors.Is(sink.err, ErrWriteUnconfirmed) {
		t.Fatalf("reentrant notification: calls=%d err=%v", sink.calls, sink.err)
	}
}
