package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validSnapshot is a snapshot that passes the integrity check a load makes.
func validSnapshot() Snapshot {
	s := Snapshot{Repository: "/repo", Files: []FileChange{{Path: "a.go"}}}
	raw, _ := json.Marshal(s)
	s.Digest = digest(raw)
	return s
}

// lazyFixture is a jobs home holding one run's review sidecar, written by a
// first book, the way a previous process left it.
func lazyFixture(t *testing.T, actionState, proposalState string) *jobfiles.Store {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	for _, run := range []string{"run1", "run2"} {
		if err := jobs.Write(jobfiles.Job{ID: run, Kind: "dag", State: jobfiles.StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	first := newBook(jobs, quiet())
	err = first.with(func() error {
		first.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: Proposal{ID: "prop1", RunID: "run1", State: proposalState, Revision: 1,
			Snapshot: validSnapshot()}})
		if actionState != "" {
			_, e := first.addAction(actionRow{Task: "task1", Command: "c1", Principal: "p", ProposalID: "prop1", Action: "approve", State: actionState})
			return e
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func lazyHost(t *testing.T, jobs *jobfiles.Store) *Host {
	t.Helper()
	store := &Store{book: newBook(jobs, quiet()), log: quiet()}
	host, err := NewHostWithCoAuthors(context.Background(), store, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	return host
}

// Constructing the host reads nothing; Load reads the run and starts the executor.
func TestHostConstructionReadsNothingUntilLoad(t *testing.T) {
	host := lazyHost(t, lazyFixture(t, "", "proposed"))
	if host.book.synced || len(host.book.proposals) != 0 || host.started {
		t.Fatalf("construction read the book: synced=%v proposals=%d executor=%v", host.book.synced, len(host.book.proposals), host.started)
	}
	if err := host.Load(); err != nil {
		t.Fatal(err)
	}
	if !host.book.synced || len(host.book.proposals) != 1 || !host.started || host.book.stats.loaded != 1 || host.book.stats.bytes == 0 {
		t.Fatalf("load: synced=%v proposals=%d executor=%v stats=%+v", host.book.synced, len(host.book.proposals), host.started, host.book.stats)
	}
	rows, err := host.RunProposals(context.Background(), "p", "run1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %v err %v", rows, err)
	}
}

// A request that arrives before anyone started the load starts it and waits for it.
func TestRequestBeforeLoadStartsAndWaitsForIt(t *testing.T) {
	host := lazyHost(t, lazyFixture(t, "", "proposed"))
	rows, err := host.RunProposals(context.Background(), "p", "run1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %v err %v", rows, err)
	}
}

// A request during a running load waits for it and then reads the loaded rows.
func TestRequestDuringLoadWaitsThenSucceeds(t *testing.T) {
	jobs := lazyFixture(t, "", "proposed")
	store := &Store{book: newBook(jobs, quiet()), log: quiet()}
	store.book.gate.arm(func() {}) // nobody starts the load on its own in this test
	release := make(chan struct{})
	loadDone := make(chan error, 1)
	go func() {
		loadDone <- store.book.gate.run(func() error {
			<-release
			return store.book.locked(func() error { return nil })
		})
	}()
	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		store.book.gate.mu.Lock()
		loading := store.book.gate.state == gateLoading
		store.book.gate.mu.Unlock()
		if loading {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the load never started")
		}
	}
	got := make(chan error, 1)
	go func() {
		rows, err := store.RunProposals(WithCaller(context.Background(), "test.route"), "p", "run1")
		if err == nil && len(rows) != 1 {
			err = errors.New("empty rows after the wait")
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("a request answered before the load finished: %v", err)
	case <-time.After(2100 * time.Millisecond):
	}
	close(release)
	if err := <-loadDone; err != nil {
		t.Fatal(err)
	}
	if err := <-got; err != nil {
		t.Fatalf("request after the wait: %v", err)
	}
}

// A long-held load returns the established refusal and keeps the warning at its decision point.
func TestRequestWaitBoundReturnsLoadingRefusal(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	store := &Store{book: newBook(lazyFixture(t, "", "proposed"), log), log: log}
	store.book.gate.arm(func() {})
	started := time.Now()
	err := store.book.gate.await(context.Background(), "test.route", 10*time.Millisecond, log)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.CauseType != seam.RefusalStartupIncomplete ||
		!IsLoading(err) || !strings.Contains(typed.Message, "Review history is still loading") {
		t.Fatalf("wait refusal was not plain and retryable: %+v", err)
	}
	if waited := time.Since(started); waited < 10*time.Millisecond || waited > time.Second {
		t.Fatalf("waited %v for injected 10ms bound", waited)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "still_loading") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("load wait expiry warning missing: %s", logs.String())
	}
}

// After a failed load every request gets the real cause at once; one retry is
// started in the background only when the last attempt is old enough.
func TestRequestAfterFailedLoadGetsTheCause(t *testing.T) {
	store := &Store{book: newBook(lazyFixture(t, "", "proposed"), quiet()), log: quiet()}
	var retries atomic.Int32
	store.book.gate.arm(func() { retries.Add(1) })
	cause := errors.New("review: run run1 review file is unreadable: disk on fire")
	if err := store.book.gate.run(func() error { return cause }); !errors.Is(err, cause) {
		t.Fatalf("run returned %v", err)
	}
	for i := 0; i < 2; i++ {
		started := time.Now()
		_, err := store.RunProposals(context.Background(), "p", "run1")
		if err == nil || IsLoading(err) || !strings.Contains(err.Error(), "disk on fire") || time.Since(started) > time.Second {
			t.Fatalf("request %d: %v after %v", i, err, time.Since(started))
		}
	}
	if retries.Load() != 0 {
		t.Fatalf("a retry started %d times inside %v of the failure", retries.Load(), loadRetryEvery)
	}
	store.book.gate.mu.Lock()
	store.book.gate.last = time.Now().Add(-2 * loadRetryEvery)
	store.book.gate.mu.Unlock()
	_, _ = store.RunProposals(context.Background(), "p", "run1")
	_, _ = store.RunProposals(context.Background(), "p", "run1")
	for deadline := time.Now().Add(time.Second); retries.Load() == 0 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
	}
	if retries.Load() != 1 {
		t.Fatalf("expected exactly one background retry, got %d", retries.Load())
	}
}

// After the load, operations do not list the sidecars again: a sidecar written
// behind the book's back stays unseen until the archive stamp moves, and an
// archived run is let go when it does.
func TestOperationsAfterLoadDoNotRelist(t *testing.T) {
	jobs := lazyFixture(t, "", "proposed")
	host := lazyHost(t, jobs)
	if err := host.Load(); err != nil {
		t.Fatal(err)
	}
	if err := jobs.WriteSidecar("run2", jobfiles.ReviewExt, runFile{Proposals: []*proposalRow{{Principal: "p", OriginKind: "worker_proposal",
		Proposal: Proposal{ID: "prop2", RunID: "run2", State: "proposed", Revision: 1, Snapshot: validSnapshot()}}}, Actions: []*actionRow{}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if rows, err := host.RunProposals(ctx, "p", "run2"); err != nil || len(rows) != 0 {
			t.Fatalf("op %d listed the folder again: rows %v err %v", i, rows, err)
		}
	}
	if err := jobs.Archive("run1"); err != nil {
		t.Fatal(err)
	}
	if rows, err := host.RunProposals(ctx, "p", "run1"); err != nil || len(rows) != 0 {
		t.Fatalf("archived run still in the book: rows %v err %v", rows, err)
	}
	if rows, err := host.RunProposals(ctx, "p", "run2"); err != nil || len(rows) != 1 {
		t.Fatalf("run2 not picked up after the archive stamp moved: rows %v err %v", rows, err)
	}
}

// A resync that cannot list (the jobs home refuses) serves what was read.
func TestResyncFailureServesRowsAlreadyRead(t *testing.T) {
	jobs := lazyFixture(t, "", "proposed")
	host := lazyHost(t, jobs)
	if err := host.Load(); err != nil {
		t.Fatal(err)
	}
	host.Close()
	if err := jobs.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := host.RunProposals(context.Background(), "p", "run1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("a refused resync broke a read: rows %v err %v", rows, err)
	}
}

// The sweep that marks an interrupted landing runs in the load, once.
func TestLoadMarksInterruptedLandingOnce(t *testing.T) {
	jobs := lazyFixture(t, "running", "landing")
	host := lazyHost(t, jobs)
	if host.book.synced {
		t.Fatal("construction swept the book")
	}
	if err := host.Load(); err != nil {
		t.Fatal(err)
	}
	if err := host.Load(); err != nil {
		t.Fatal(err)
	}
	if a, p := host.book.actions[0], host.book.proposals[0]; a.State != "interrupted" || p.Proposal.State != "interrupted" || p.Proposal.Revision != 2 {
		t.Fatalf("action %q proposal %q revision %d", a.State, p.Proposal.State, p.Proposal.Revision)
	}
}
