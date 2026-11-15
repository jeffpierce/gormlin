package dag

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type deletionReadGateContext struct {
	context.Context
	entered, release chan struct{}
	once             sync.Once
}

func (c *deletionReadGateContext) Err() error {
	c.once.Do(func() { close(c.entered); <-c.release })
	return c.Context.Err()
}

func TestDeletionGuardUseRetainsExactJobsUntilDrain(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h}
	use, err := s.beginDeletionGuardUse()
	if err != nil {
		t.Fatal(err)
	}
	if err = use.retain(h.Jobs); err != nil {
		t.Fatal(err)
	}
	done := s.BeginDeletionGuardDrain()
	if err = h.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("entered guard did not retain its original Jobs wrapper: %v", err)
	}
	select {
	case <-done:
		t.Fatal("guard drain finished before the guard returned")
	default:
	}
	use.finish()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("guard's exact Jobs use did not drain")
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDeletionGuardPreservesPureValidationBeforeJobsUse(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, conversations: conversation.NewStore(h, nil)}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	bad := jobfiles.Job{ID: "run", Kind: kindDAG, State: jobfiles.StateDone, Body: json.RawMessage(`{`)}
	if err = s.VerifyJobDeletion(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "read retained Jobs run") {
		t.Fatalf("malformed-job validation lost precedence: %v", err)
	}
	job := jobfiles.Job{ID: "run", Kind: kindDAG, State: jobfiles.StateRunning, Owner: jobfiles.Owner{ConversationID: "parent", StandingAgentID: "agent"}, Body: json.RawMessage(`{"run_id":"run","parent":{"conversation_id":"parent","standing_agent_id":"agent"},"state":"running","tasks":[]}`)}
	if err = s.VerifyJobDeletion(context.Background(), job); err == nil || !strings.Contains(err.Error(), "has not reached") {
		t.Fatalf("nonterminal validation lost precedence: %v", err)
	}
	job.State = jobfiles.StateDone
	job.Body = json.RawMessage(`{"run_id":"run","parent":{"conversation_id":"parent","standing_agent_id":"agent"},"state":"completed","tasks":[]}`)
	if err = s.VerifyJobDeletion(context.Background(), job); err != nil {
		t.Fatalf("a job with no retained child reads changed behavior: %v", err)
	}
	select {
	case <-s.BeginDeletionGuardDrain():
	case <-time.After(5 * time.Second):
		t.Fatal("pure guard uses did not drain")
	}
}

func TestDeletionGuardRetainsJobsThroughActualChildRead(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	s := &Store{homes: h, conversations: conversation.NewStore(h, nil)}
	if err = h.Jobs.Write(jobfiles.Job{ID: "child", Kind: "child", State: jobfiles.StateDone, Body: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	run := jobfiles.Job{ID: "run", Kind: kindDAG, State: jobfiles.StateDone, Owner: jobfiles.Owner{ConversationID: "parent", StandingAgentID: "agent"}, Body: json.RawMessage(`{"run_id":"run","parent":{"conversation_id":"parent","standing_agent_id":"agent"},"state":"completed","tasks":[{"id":"task","attempts":[{"id":"attempt","state":"completed","work_origin_id":"child"}]}]}`)}
	ctx := &deletionReadGateContext{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{})}
	var releaseGuard, releaseSidecar sync.Once
	rootEntered, rootRelease := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		releaseGuard.Do(func() { close(ctx.release) })
		releaseSidecar.Do(func() { close(rootRelease) })
	})
	guardResult := make(chan error, 1)
	go func() { guardResult <- s.VerifyJobDeletion(ctx, run) }()
	select {
	case <-ctx.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("actual deletion guard did not reach its child-read boundary")
	}
	sidecarResult := make(chan error, 1)
	go func() {
		sidecarResult <- h.Jobs.WithSidecarPath("child", jobfiles.DAGLogExportsExt, func(string) error {
			close(rootEntered)
			<-rootRelease
			return nil
		})
	}()
	select {
	case <-rootEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("test did not fence the child read")
	}
	releaseGuard.Do(func() { close(ctx.release) })
	deadline := time.After(5 * time.Second)
	for {
		s.deletionGuardUses.mu.Lock()
		retained := false
		for use := range s.deletionGuardUses.uses {
			retained = retained || use.lease != nil
		}
		s.deletionGuardUses.mu.Unlock()
		if retained {
			break
		}
		select {
		case <-deadline:
			t.Fatal("actual guard did not retain its original Jobs use")
		case <-time.After(time.Millisecond):
		}
	}
	drained := s.BeginDeletionGuardDrain()
	select {
	case <-drained:
		t.Fatal("guard drain finished while the child read was fenced")
	default:
	}
	releaseSidecar.Do(func() { close(rootRelease) })
	if err = <-sidecarResult; err != nil {
		t.Fatal(err)
	}
	if err = <-guardResult; err == nil {
		t.Fatal("incomplete synthetic child evidence was accepted")
	}
	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatal("guard use did not drain after the actual child read returned")
	}
}
