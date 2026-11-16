package jobs

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A move to the background and the execution deadline sent at the same
// instant: the one writer records exactly one of them, the other is refused,
// and the log says which won. Moved first: the job has no deadline and is not
// cancelled. Deadline first: the job is being stopped and nothing was moved.
func TestMoveAndDeadlineAtTheSameInstantResolveToOneOutcome(t *testing.T) {
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store := NewStore(h, log)
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 7, CreationToken: "host"}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}
	parent := seam.JobParent{OperationID: "op", CommandID: "cmd", UsageAttemptID: "usage", Conversation: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a"},
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionString("1")}
	moves, deadlines := 0, 0
	const rounds = 24
	for round := 0; round < rounds; round++ {
		admission, err := store.AdmitForeground(context.Background(), seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{PrincipalID: "p", HostID: "h", OperationID: "op", ToolCallID: seam.OpaqueID(fmt.Sprintf("tool-%d", round))}},
			seam.JobForegroundIntent{Parent: parent, ExecutionDeadline: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		var move seam.JobDetachAdmission
		var fence seam.JobForegroundFence
		var moveErr, fenceErr error
		doMove := func() {
			move, moveErr = store.TransferWaiter(context.Background(), seam.JobDetachCommand{CommandID: seam.OpaqueID(fmt.Sprintf("move-%d", round)), Target: admission.Waiter.JobWaiterTarget, Actor: actor}, owner)
		}
		doDeadline := func() {
			fence, fenceErr = store.FenceForeground(context.Background(), admission.Waiter.JobWaiterIdentity, owner, seam.JobFenceExecutionDeadline)
		}
		switch round {
		case 0: // the deadline is recorded first
			doDeadline()
			doMove()
		case 1: // the move is recorded first
			doMove()
			doDeadline()
		default: // both at once; the writer picks
			start := make(chan struct{})
			var both sync.WaitGroup
			both.Add(2)
			go func() { defer both.Done(); <-start; doMove() }()
			go func() { defer both.Done(); <-start; doDeadline() }()
			close(start)
			both.Wait()
		}
		if moveErr != nil || fenceErr != nil {
			t.Fatalf("round %d: move %v, deadline %v", round, moveErr, fenceErr)
		}
		job, err := store.Get(context.Background(), admission.Job.JobTarget)
		if err != nil {
			t.Fatal(err)
		}
		waiter, err := store.ReadWaiter(context.Background(), admission.Waiter.JobWaiterIdentity)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case move.Refusal == "" && move.Action.State == seam.JobActionDetached && !fence.Applied:
			moves++
			if job.CancelRequested || waiter.State != seam.JobWaiterTransferred || waiter.FenceReason != "" {
				t.Fatalf("round %d: the move won but the deadline still marked the job: %+v %+v", round, job, waiter)
			}
		case move.Refusal == seam.JobDetachRefusedDeadline && fence.Applied:
			deadlines++
			if !job.CancelRequested || waiter.State != seam.JobWaiterAttached || waiter.FenceReason != seam.JobFenceExecutionDeadline || waiter.TransferCommandID != "" {
				t.Fatalf("round %d: the deadline won but the job was moved: %+v %+v", round, job, waiter)
			}
		default:
			t.Fatalf("round %d: not exactly one outcome: move %+v, deadline applied=%v", round, move, fence.Applied)
		}
		// A later deadline fence, asked again, changes nothing either way.
		if again, err := store.FenceForeground(context.Background(), admission.Waiter.JobWaiterIdentity, owner, seam.JobFenceExecutionDeadline); err != nil || again.Applied != fence.Applied {
			t.Fatalf("round %d: a repeated deadline changed the outcome: %+v, %v", round, again, err)
		}
	}
	text := logs.String()
	if got := strings.Count(text, "decision=moved_to_background_first"); got < moves {
		t.Fatalf("%d moves won but only %d receipts say so", moves, got)
	}
	if got := strings.Count(text, "refusal=execution_deadline_reached"); got != deadlines {
		t.Fatalf("%d deadlines won but %d receipts say so", deadlines, got)
	}
	if moves == 0 || deadlines == 0 {
		t.Fatalf("both orders must be seen: moves %d, deadlines %d", moves, deadlines)
	}
	t.Logf("%d rounds: the move won %d, the deadline won %d", rounds, moves, deadlines)
}
