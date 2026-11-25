package conversation

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// decisionReadAppendContext runs append once, when a retained-history walk
// checks its context for the at-th time (the first when at is 0): inside the
// lookup of a retained decision (verify false) or inside its verification
// under the command reservation (verify true). It is the moment a reply
// streaming in another conversation lands while a run's child decision is
// read.
type decisionReadAppendContext struct {
	context.Context
	verify bool
	at     int32
	calls  atomic.Int32
	once   sync.Once
	append func()
}

func (c *decisionReadAppendContext) Err() error {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	walking, verifying := false, false
	for first := true; ; first = false {
		frame, more := frames.Next()
		if first {
			walking = strings.HasSuffix(frame.Function, ".walkRetainedWorkHome") || strings.HasSuffix(frame.Function, ".readIndexedWorkCommands")
		}
		verifying = verifying || strings.HasSuffix(frame.Function, ".retainedWorkReplay")
		if !more {
			break
		}
	}
	if walking && verifying == c.verify && c.calls.Add(1) >= max(c.at, 1) {
		c.once.Do(c.append)
	}
	return c.Context.Err()
}

// coldDecisionFixture retains one refused work decision in its transcript and
// forgets it in memory, as a restarted process holds it.
func coldDecisionFixture(t *testing.T) (*Store, *WorkProducer, *WorkDispatch, seam.WorkAdmissionDecision) {
	t.Helper()
	s, producer, dispatch, send, accepted := workStopFixture(t)
	forgetCommand(t, dispatch.command.CommandID)
	accepted.State = seam.AcceptanceRejected
	accepted.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
	decision, _, err := dispatch.RecordWorkDecision(context.Background(), send, accepted, seam.OutcomeFailed)
	if err != nil || decision == nil {
		t.Fatalf("record the decision: %+v %v", decision, err)
	}
	work.mu.Lock()
	delete(work.decisions, workDecisionKey{dispatch.command.WorkOriginID, dispatch.command.CommandID})
	delete(work.decided, dispatch.command.CommandID)
	delete(work.freshOrigins, dispatch.command.WorkOriginID)
	delete(work.plans, dispatch.command.WorkOriginID)
	delete(work.planCommands, dispatch.command.CommandID)
	work.mu.Unlock()
	return s, producer, dispatch, *decision
}

// A run reads a child's retained admission decision while other conversations
// stream their replies. A line appended to another conversation during the
// lookup or during the verification fails neither, and the answer is the
// retained decision.
func TestRetainedDecisionReadIgnoresAnotherConversationsAppend(t *testing.T) {
	for _, step := range []struct {
		name   string
		verify bool
	}{{"during the lookup", false}, {"during the verification", true}} {
		t.Run(step.name, func(t *testing.T) {
			s, producer, dispatch, want := coldDecisionFixture(t)
			files, err := s.archiveFiles()
			if err != nil {
				t.Fatal(err)
			}
			appended := false
			ctx := &decisionReadAppendContext{Context: context.Background(), verify: step.verify, append: func() {
				if err := files.AppendFact(context.Background(), string(producer.identity.ConversationID), "synthetic_change", map[string]bool{"changed": true}); err != nil {
					t.Errorf("append to the parent conversation: %v", err)
				}
				appended = true
			}}
			got, err := s.ReadWorkAdmissionDecision(ctx, producer, dispatch.command.WorkOriginID, dispatch.command.CommandID)
			if !appended {
				t.Fatal("the retained-history walk never ran")
			}
			if err != nil {
				t.Fatalf("an append to another conversation refused the decision read: %v", err)
			}
			if got.DecisionID != want.DecisionID || got.ReceiptID != want.ReceiptID || got.Outcome != want.Outcome {
				t.Fatalf("read %+v, retained %+v", got, want)
			}
		})
	}
}

// Moving the decision's own transcript still fails the read: before the
// lookup lists it, the lookup fails; after the lookup has read it (the walk's
// second check) and before the verification pins, the verification fails.
func TestRetainedDecisionReadFailsWhenItsTranscriptMoves(t *testing.T) {
	for _, step := range []struct {
		name  string
		at    int32
		cause string
	}{{"during the lookup", 1, "work_decision_history"}, {"between the lookup and the verification", 2, "work_decision_history_changed"}} {
		t.Run(step.name, func(t *testing.T) {
			s, producer, dispatch, _ := coldDecisionFixture(t)
			files, err := s.archiveFiles()
			if err != nil {
				t.Fatal(err)
			}
			moved := false
			ctx := &decisionReadAppendContext{Context: context.Background(), at: step.at, append: func() {
				if err := files.moveToArchive(string(dispatch.command.Target.ConversationID)); err != nil {
					t.Errorf("archive the child conversation: %v", err)
				}
				moved = true
			}}
			_, err = s.ReadWorkAdmissionDecision(ctx, producer, dispatch.command.WorkOriginID, dispatch.command.CommandID)
			if !moved {
				t.Fatal("the retained-history walk never reached that check")
			}
			requireJournalCause(t, err, step.cause)
		})
	}
}

// Between the lookup and the verification, a move of the decision's own
// transcript is a change; lines appended to it are not.
func TestPinnedTranscriptKeptAcrossInstants(t *testing.T) {
	s, _, dispatch, _ := coldDecisionFixture(t)
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	child := string(dispatch.command.Target.ConversationID)
	before, err := pinWorkReplayHome(files)
	if err != nil {
		t.Fatal(err)
	}
	if err = files.AppendFact(context.Background(), child, "synthetic_change", map[string]bool{"changed": true}); err != nil {
		t.Fatal(err)
	}
	appended, err := pinWorkReplayHome(files)
	if err != nil {
		t.Fatal(err)
	}
	if !before.keeps(appended, child) {
		t.Fatal("a line appended to the transcript was taken for a change")
	}
	if err = files.moveToArchive(child); err != nil {
		t.Fatal(err)
	}
	moved, err := pinWorkReplayHome(files)
	if err != nil {
		t.Fatal(err)
	}
	if before.keeps(moved, child) || appended.keeps(moved, child) {
		t.Fatal("a moved transcript was taken for the pinned one")
	}
}
