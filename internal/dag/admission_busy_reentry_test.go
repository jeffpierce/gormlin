package dag

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reenterAdmissionPool struct {
	pool routing.Pool
	call func(context.Context)
}

type busyAdmissionPool struct{}

func (busyAdmissionPool) Get(context.Context, string) (routing.Pool, bool, error) {
	return routing.Pool{}, false, fmt.Errorf("pool dependency: %w", jobfiles.ErrFinalizationBusy)
}
func (busyAdmissionPool) Decide(context.Context, routing.DecisionState) (routing.Verdict, error) {
	return routing.Verdict{}, errors.New("unexpected decision")
}

func (p reenterAdmissionPool) Get(ctx context.Context, id string) (routing.Pool, bool, error) {
	p.call(ctx)
	return p.pool, id == p.pool.ID, nil
}
func (p reenterAdmissionPool) Decide(context.Context, routing.DecisionState) (routing.Verdict, error) {
	return routing.Verdict{}, nil
}

// The pool callback is an actual synchronous participant in the operator retry
// path. Nested work must return before the outer owner can release admission.
func TestAdmissionPoolReentryIsRetryableWithoutEffects(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "panic"}[panics], func(t *testing.T) {
			s, run, reviewed, _ := taskStore("", "a", "b")
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s.homes = h
			endpoint := setupReplayControlFixture(t, s)
			run.Principal = string(endpoint.PrincipalID)
			level := 0
			reviewed.Key, reviewed.Spec.Key, reviewed.State, reviewed.Current = "work", "work", "pending", "work-attempt"
			reviewed.Attempts = []*attemptDoc{{ID: reviewed.Current, State: "completed", Level: &level, CreatedAt: now()}}
			reviewed.Pending = &pendingEscalation{ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-attempt", MinLevel: 1}
			reviewer := &taskDoc{ID: "reviewer", Key: "review", Spec: seam.DAGTaskSpec{Key: "review", Reviews: "work"}, State: "pending", Current: "review-attempt", Attempts: []*attemptDoc{{ID: "review-attempt", State: "completed", Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs evidence", ReviewedTaskID: reviewed.ID, ReviewedAttemptID: reviewed.Current}}}}
			run.CreatedAt, run.State, run.Tasks = now(), "running", []*taskDoc{reviewed, reviewer}
			if err = s.insert(run); err != nil {
				t.Fatal(err)
			}
			other := &runDoc{RunID: "stop-run", Principal: string(endpoint.PrincipalID), State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "ready", State: "ready"}}}
			if err = s.insert(other); err != nil {
				t.Fatal(err)
			}
			s.holdAfterRefusal(run.RunID, reviewed.ID)
			cmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "command", RunID: run.RunID, TaskID: reviewed.ID, ExpectedAttemptID: reviewed.Current, Action: seam.DAGActionRetryAt, RetryChoice: "member:0"}
			original := s.pools.(onePool).pool
			s.pools = reenterAdmissionPool{pool: original, call: func(context.Context) { panic("refusal consulted pool") }}
			agentCmd := cmd
			agentCmd.FromAgent = true
			// Test the review owner's refusal of an agent with no caller
			// independently; the actual public entrypoint additionally requires
			// accepted tool provenance.
			_, refused := s.reviewHoldControl(context.Background(), agentCmd)
			var refusedTyped seam.TypedError
			if !errors.As(refused, &refusedTyped) || refusedTyped.UnderlyingCause.Type != "review_hold_not_parent" {
				t.Fatalf("agent refusal: %v", refused)
			}
			// The same operator command may be retried after a definite busy refusal.
			s.admit.Lock()
			_, busy := s.ControlDAG(context.Background(), cmd)
			s.admit.Unlock()
			if !taskAdmissionBusy(busy) {
				t.Fatalf("operator busy: %v", busy)
			}
			seen := make(chan error, 5)
			s.pools = reenterAdmissionPool{pool: original, call: func(ctx context.Context) {
				for _, target := range []seam.OpaqueID{run.RunID, "another-run"} {
					_, e := s.admitTask(ctx, nil, target, "task", false)
					seen <- e
				}
				seen <- s.RecoverAdmissions(ctx, run.RunID)
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				_, e := s.admitTask(cancelled, nil, run.RunID, "task", false)
				seen <- e
				_, e = s.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "stop-command", RunID: other.RunID, Action: seam.DAGActionStopRun})
				seen <- e
				if panics {
					panic("pool callback")
				}
			}}
			done := make(chan any, 1)
			go func() {
				defer func() {
					if p := recover(); p != nil {
						done <- p
					}
				}()
				_, e := s.ControlDAG(context.Background(), cmd)
				done <- e
			}()
			for i := 0; i < 5; i++ {
				select {
				case e := <-seen:
					if i < 3 && !taskAdmissionBusy(e) {
						t.Fatalf("nested %d: %v", i, e)
					}
					if i == 3 && !errors.Is(e, context.Canceled) {
						t.Fatalf("cancelled: %v", e)
					}
					if i == 4 && e != nil {
						t.Fatalf("independent Stop: %v", e)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("nested admission blocked")
				}
			}
			select {
			case result := <-done:
				if panics && result != "pool callback" {
					t.Fatalf("panic: %v", result)
				}
				if !panics && result != nil {
					t.Fatalf("outer retry: %v", result)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("outer admission blocked")
			}
			if !s.admit.TryLock() {
				t.Fatal("admission lock retained")
			}
			s.admit.Unlock()
			if err = s.read(run.RunID, func(saved *runDoc) error {
				work := saved.task(reviewed.ID)
				if panics && (work.State != "held" || work.Attempts[0].Operator != nil) {
					t.Fatalf("panic wrote retry: %+v", work)
				}
				if !panics && (work.State != "pending" || work.Attempts[0].Operator == nil) {
					t.Fatalf("retry not retained: %+v", work)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// An executor pass must not turn temporary admission contention into a
// durable task refusal; its caller can retry the same ready task later.
func TestAdvanceReportsAdmissionBusyWithoutHoldingTask(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "transcripts")
	files, err := conversation.NewTranscriptFiles(path)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC()
	if err = files.AppendFact(ctx, "parent", "root", conversation.ConversationRoot{StandingAgentID: "agent", CreatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if err = files.AppendFact(ctx, "parent", "head", conversation.Head{ConversationID: "parent", HeadID: "head", CommittedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err = c.EnableTranscriptFiles(path); err != nil {
		t.Fatal(err)
	}
	s, run, task, _ := taskStore("", "a")
	s.homes, s.conversations, s.lifetime = h, c, ctx
	run.Principal, run.Parent, run.State, run.CreatedAt = "principal", seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent", HeadID: "head"}, "running", now()
	task.State = "ready"
	run.Tasks = []*taskDoc{task}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	s.admit.Lock()
	count, err := s.Advance(ctx, run.RunID, 1)
	s.admit.Unlock()
	if count != 0 || !taskAdmissionBusy(err) {
		t.Fatalf("advance: count=%d err=%v", count, err)
	}
	if err = s.read(run.RunID, func(saved *runDoc) error {
		if got := saved.task(task.ID); got.State != "ready" || got.Reason != "" || len(got.Attempts) != 0 {
			t.Fatalf("busy changed task: %+v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A wrapped Jobs pin conflict from the actual pool callback must remain
	// retryable and must not become task_pool_unreadable or task_held.
	s.configuration = config.NewAuthority(config.Config{}, nil)
	s.pools = busyAdmissionPool{}
	count, err = s.Advance(ctx, run.RunID, 1)
	if count != 0 || !errors.Is(err, jobfiles.ErrFinalizationBusy) {
		t.Fatalf("pinned advance: count=%d err=%v", count, err)
	}
	if err = s.read(run.RunID, func(saved *runDoc) error {
		if got := saved.task(task.ID); got.State != "ready" || got.Reason != "" || len(got.Attempts) != 0 {
			t.Fatalf("pinned conflict changed task: %+v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.mutate(run.RunID, func(saved *runDoc) error {
		got := saved.task(task.ID)
		got.State, got.Reason = "pending", reasonEscalating
		got.Pending = &pendingEscalation{ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-attempt"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	producer, _, err := s.OpenWorkProducer(ctx, ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.advanceReviews(ctx, producer, run.RunID); !errors.Is(err, jobfiles.ErrFinalizationBusy) {
		t.Fatalf("review conflict lost: %v", err)
	}
}
