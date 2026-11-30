package dag

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func dedupeStore(t *testing.T) (*Store, *lockedBuffer) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	return &Store{homes: h, log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}, logs
}

// A second request with the same command id is the one thing command-id dedupe
// still refuses or answers: it never starts a second child admission.
func TestRetryCommandIDRepeatIsDeduped(t *testing.T) {
	s, logs := dedupeStore(t)
	ctx := context.Background()
	req := jobfiles.DAGReplayRequest{PrincipalID: "principal", CommandID: "retry-1", Operation: string(seam.DAGActionRetry), RunID: "run-1", CanonicalRequest: []byte(`{"task":"a"}`)}
	first, err := s.findOrBeginReplay(ctx, req)
	if err != nil || !first.Created {
		t.Fatalf("first request must own the command: %+v %v", first, err)
	}
	// The first attempt started and has not recorded its end: a repeat is not run.
	repeat, err := s.findOrBeginReplay(ctx, req)
	if err != nil || repeat.Created || repeat.Record.Phase != "intent" {
		t.Fatalf("repeat must find the first attempt's intent: %+v %v", repeat, err)
	}
	if _, err = s.reconcileControlReplay(ctx, repeat, req.CanonicalRequest, ""); err == nil || refusalCause(err) != "command_already_started" {
		t.Fatalf("repeat of an unfinished retry must be refused as already started: %v", err)
	}
	if !strings.Contains(logs.String(), "DAG repeated command id not run again") || !strings.Contains(logs.String(), "command_id=retry-1") {
		t.Fatalf("the refusal left no log line:\n%s", logs.String())
	}
	// Once the first attempt records its result, a repeat gets that result.
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: "retry-1", RunID: "run-1", ReceiptID: "receipt", Disposition: "retried", Revision: 3}
	s.finishReplay(ctx, first.Job, replayMutationOutcome(&out))
	done, err := s.findOrBeginReplay(ctx, req)
	if err != nil || done.Created || done.Record.Phase != "result" {
		t.Fatalf("repeat after the result must find it: %+v %v", done, err)
	}
	got, err := decodeReplayOutcome(done.Record)
	if err != nil || got.Disposition != "retried" || got.ReceiptID != "receipt" {
		t.Fatalf("repeat did not get the original result: %+v %v", got, err)
	}
	// The same id for a different request is a conflict, not a replay.
	other := req
	other.CanonicalRequest = []byte(`{"task":"b"}`)
	if _, err = s.findOrBeginReplay(ctx, other); refusalCause(err) != "command_reused" {
		t.Fatalf("a reused command id must be refused: %v", err)
	}
}

// A result that cannot be saved after the action ran is a WARN, not an error
// handed to the caller of an action that already happened.
func TestFinishReplayFailureIsLoggedNotReturned(t *testing.T) {
	s, logs := dedupeStore(t)
	intent := jobfiles.Job{ID: "drc_missing", Kind: "command", State: "running"}
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: "c", RunID: "r", Disposition: "created"}
	s.finishReplay(context.Background(), intent, replayMutationOutcome(&out)) // returns nothing: cannot fail the caller
	if !strings.Contains(logs.String(), "DAG command result not saved") || !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("an unsaved result left no WARN:\n%s", logs.String())
	}
}
