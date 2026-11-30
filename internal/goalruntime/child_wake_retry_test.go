package goalruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func childWakeRetryFixture(t *testing.T) (*Runtime, *conversation.Store, *homes.Homes, seam.GoalReceipt, seam.JobRecord, seam.ConversationCoordinate) {
	t.Helper()
	return childWakeRetryFixtureLogged(t, nil)
}

// childWakeRetryFixtureLogged is childWakeRetryFixture with the homes' logger (the jobs store's scan receipts go to it).
func childWakeRetryFixtureLogged(t *testing.T, log *slog.Logger) (*Runtime, *conversation.Store, *homes.Homes, seam.GoalReceipt, seam.JobRecord, seam.ConversationCoordinate) {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, log)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err = c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	createdConversation, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "new"}, Title: "Goal"})
	if err != nil {
		t.Fatal(err)
	}
	coord := createdConversation.Conversation
	g := goals.NewStore(h, originalTarget{}, log)
	spec := seam.GoalSpec{Objective: "wait", Target: seam.GoalTarget{StandingAgentID: coord.StandingAgentID, Original: coord}}
	created, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "parent", PrincipalID: "p", StandingAgentID: coord.StandingAgentID, ConversationID: coord.ConversationID, WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	job := seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, State: seam.JobTerminal, Outcome: seam.JobSucceeded}
	body, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: job})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateDone, Body: body}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := g.LinkGoalChildJobToParentOperation(ctx, "parent", job.JobTarget); err != nil || !found {
		t.Fatalf("link: %v %v", found, err)
	}
	d, err := g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "parent", OutstandingChildWork: []seam.OpaqueID{job.JobID}})
	if err != nil || d.Outcome != seam.GoalBoundaryAwaitChildren {
		t.Fatalf("await: %+v %v", d, err)
	}
	return New(g, nil), c, h, created, job, coord
}

func syntheticChildRoute(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
	return seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 1, CredentialReference: "credential", CredentialGeneration: 1, ConfigurationRevision: 1, BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, ExplicitUnverified: true}, ObservationProvenance: seam.RouteModelObservationUnavailable}, 1, nil
}

func TestChildWakeReentryAndCancelledOwnerRetry(t *testing.T) {
	r, c, _, goal, job, coord := childWakeRetryFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	called := false
	selectCancelled := func(callbackCtx context.Context, _ seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
		called = true
		if err := r.ObserveChildJobTerminal(context.Background(), context.Background(), c, job, nil); err != nil {
			t.Fatalf("same-job callback: %v", err)
		}
		conflicting := job
		conflicting.Outcome = seam.JobFailed
		if err := r.ObserveChildJobTerminal(context.Background(), context.Background(), c, conflicting, nil); err == nil || !strings.Contains(err.Error(), "not yet safely retained") {
			t.Fatalf("conflicting callback was coalesced: %v", err)
		}
		cancel()
		return seam.RouteModelCoordinate{}, 0, callbackCtx.Err()
	}
	err := r.ObserveChildJobTerminal(ctx, context.Background(), c, job, selectCancelled)
	if !called || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled first owner: called=%v err=%v", called, err)
	}
	pending, err := r.store.PendingChildJobWakes(context.Background())
	if err != nil || len(pending) != 1 || pending[0].Phase != "started" || pending[0].Decision != nil {
		t.Fatalf("retained before retry: %+v %v", pending, err)
	}
	if err = r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute); err != nil {
		t.Fatalf("retry: %v", err)
	}
	wakes, err := c.ReadPendingWakes(context.Background(), coord.StandingAgentID, coord.ConversationID, 0, 10)
	if err != nil || len(wakes.Wakes) != 1 {
		t.Fatalf("retry did not queue one wake: %+v %v", wakes, err)
	}
	if err = r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute); err != nil {
		t.Fatalf("live retry: %v", err)
	}
	wakes, err = c.ReadPendingWakes(context.Background(), coord.StandingAgentID, coord.ConversationID, 0, 10)
	if err != nil || len(wakes.Wakes) != 1 {
		t.Fatalf("retry duplicated wake: %+v %v", wakes, err)
	}
	page, err := r.ReadGoal(context.Background(), seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].State != seam.GoalActive {
		t.Fatalf("goal after retry: %+v %v", page, err)
	}
}

func TestChildWakeFailedOwnerRemainsHeld(t *testing.T) {
	r, c, _, goal, job, _ := childWakeRetryFixture(t)
	failed := errors.New("selection unavailable")
	selectFailed := func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
		return seam.RouteModelCoordinate{}, 0, failed
	}
	if err := r.ObserveChildJobTerminal(context.Background(), context.Background(), c, job, selectFailed); !errors.Is(err, failed) {
		t.Fatalf("first owner error: %v", err)
	}
	if err := r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute); err == nil || !strings.Contains(err.Error(), "lifecycle changed") {
		t.Fatalf("blocked result not held: %v", err)
	}
	page, err := r.ReadGoal(context.Background(), seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].State != seam.GoalBlocked {
		t.Fatalf("failure not visible: %+v %v", page, err)
	}
}

type reentrantChildWakeSink struct {
	runtime      *Runtime
	conversation *conversation.Store
	job          seam.JobRecord
	called       atomic.Bool
	err          chan error
}

func (s *reentrantChildWakeSink) Changed(seam.StateTopic, string, int64) {
	if s.called.CompareAndSwap(false, true) {
		observeErr := s.runtime.ObserveChildJobTerminal(context.Background(), context.Background(), s.conversation, s.job, nil)
		retryErr := s.runtime.RetryChildJobWakes(context.Background(), context.Background(), s.conversation, syntheticChildRoute)
		s.err <- errors.Join(observeErr, retryErr)
	}
}

func TestChildWakeStateSinkReentryAfterDurableOutcome(t *testing.T) {
	r, c, h, _, job, _ := childWakeRetryFixture(t)
	sink := &reentrantChildWakeSink{runtime: r, conversation: c, job: job, err: make(chan error, 1)}
	h.Jobs.SetStateChangeSink(sink)
	ctx, cancel := context.WithCancel(context.Background())
	selectCancelled := func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
		cancel()
		return seam.RouteModelCoordinate{}, 0, context.Canceled
	}
	done := make(chan error, 1)
	go func() { done <- r.ObserveChildJobTerminal(ctx, context.Background(), c, job, selectCancelled) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("outer owner: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("goal state sink reentry deadlocked")
	}
	select {
	case err := <-sink.err:
		if err != nil {
			t.Fatalf("durably coalesced callback: %v", err)
		}
	default:
		t.Fatal("goal state sink did not reenter")
	}
	if err := r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute); err != nil {
		t.Fatalf("retry retained wake: %v", err)
	}
}

func TestChildWakeReconcileRetainedAndMissingJob(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint("missing=", missing), func(t *testing.T) {
			r, c, h, goal, job, _ := childWakeRetryFixture(t)
			finish, coalesced, err := r.store.TryBeginChildJobObservation(context.Background(), job.JobTarget, "completed")
			if err != nil || coalesced {
				t.Fatalf("first owner: coalesced=%v err=%v", coalesced, err)
			}
			if _, coalesced, err = r.store.TryBeginChildJobObservation(context.Background(), job.JobTarget, "completed"); err == nil || coalesced {
				t.Fatalf("uncommitted observation was silently dropped: coalesced=%v err=%v", coalesced, err)
			}
			finish() // simulate the first owner leaving before its durable write
			if missing {
				retained, _, err := h.Jobs.ReadRetained(string(job.JobID))
				if err != nil {
					t.Fatal(err)
				}
				if err = h.Jobs.DeleteIfUnchanged(retained, "isolated-test"); err != nil {
					t.Fatal(err)
				}
			} else if err := h.Jobs.Archive(string(job.JobID)); err != nil {
				t.Fatal(err)
			}
			owner := jobs.NewStore(h, nil)
			read := func(ctx context.Context, target seam.JobTarget) (seam.JobRecord, bool, error) {
				record, err := owner.Get(ctx, target)
				var coded interface{ JobErrorCode() seam.Code }
				if errors.As(err, &coded) && coded.JobErrorCode() == seam.CodeJobMissing {
					return seam.JobRecord{}, false, nil
				}
				return record, err == nil, err
			}
			err = r.ReconcileChildJobs(context.Background(), context.Background(), c, read, syntheticChildRoute)
			if missing {
				if err == nil || !strings.Contains(err.Error(), "no retained outcome") {
					t.Fatalf("missing job not held: %v", err)
				}
				outstanding, err := r.store.OutstandingChildJobs(context.Background())
				if err != nil || len(outstanding) != 1 || outstanding[0] != job.JobTarget {
					t.Fatalf("missing job outcome fabricated: %+v %v", outstanding, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			children, _, err := r.store.ChildJobRuns(context.Background(), goal.GoalID, seam.MaxGoalRuns)
			if err != nil || len(children) != 1 || children[0].State != "completed" {
				t.Fatalf("archived terminal outcome lost: %+v %v", children, err)
			}
		})
	}
}
