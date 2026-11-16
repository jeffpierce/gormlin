package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The controls a waiting command job can receive: the person's move to the
// background, the command's time limit, the turn being stopped, and a cancel.
const (
	ctlMove     = "move"
	ctlDeadline = "deadline"
	ctlTurnStop = "turn_stop"
	ctlCancel   = "cancel"
)

type controlAnswer struct {
	kind, label string
	err         error
	move        seam.JobDetachAdmission
	fence       seam.JobForegroundFence
	cancel      seam.JobCancelAdmission
}

type controlRig struct {
	store  *Store
	logs   *lockedBuffer
	owner  seam.HostProcessIdentity
	actor  seam.JobControlActor
	parent seam.JobParent
}

func newControlRig(t *testing.T) *controlRig {
	t.Helper()
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return &controlRig{store: NewStore(h, log), logs: logs,
		owner: seam.HostProcessIdentity{MachineID: "m", PID: 7, CreationToken: "host"},
		actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}},
		parent: seam.JobParent{OperationID: "op", CommandID: "cmd", UsageAttemptID: "usage",
			Conversation: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a"},
			Binding:      seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionString("1")}}
}

func (r *controlRig) admit(t *testing.T, round int) seam.JobForegroundAdmission {
	t.Helper()
	admission, err := r.store.AdmitForeground(context.Background(), seam.JobStartIntent{Owner: r.owner,
		Producer: seam.JobProducer{PrincipalID: "p", HostID: "h", OperationID: "op", ToolCallID: seam.OpaqueID(fmt.Sprintf("tool-%d", round))}},
		seam.JobForegroundIntent{Parent: r.parent, ExecutionDeadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return admission
}

// send delivers one control; the same label repeats the same command.
func (r *controlRig) send(admission seam.JobForegroundAdmission, kind, label string) controlAnswer {
	ctx := context.Background()
	answer := controlAnswer{kind: kind, label: label}
	waiter := admission.Waiter.JobWaiterIdentity
	switch kind {
	case ctlMove:
		answer.move, answer.err = r.store.TransferWaiter(ctx, seam.JobDetachCommand{CommandID: seam.OpaqueID("move-" + label),
			Target: admission.Waiter.JobWaiterTarget, Actor: r.actor}, r.owner)
	case ctlDeadline:
		answer.fence, answer.err = r.store.FenceForeground(ctx, waiter, r.owner, seam.JobFenceExecutionDeadline)
	case ctlTurnStop:
		answer.fence, answer.err = r.store.FenceForeground(ctx, waiter, r.owner, seam.JobFenceParentCancelled)
	case ctlCancel:
		answer.cancel, answer.err = r.store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: admission.Job.JobTarget,
			CommandID: seam.OpaqueID("cancel-" + label), ExpectedRevision: admission.Job.ControlRevision, Actor: r.actor})
	}
	return answer
}

// sendPair sends both controls: in order in rounds 0 and 1 (each side first
// once), released together from one gate in every later round.
func (r *controlRig) sendPair(admission seam.JobForegroundAdmission, round int, pair [2]string) [2]controlAnswer {
	var answers [2]controlAnswer
	send := func(i int) { answers[i] = r.send(admission, pair[i], fmt.Sprintf("%d-%d", round, i)) }
	switch round {
	case 0:
		send(0)
		send(1)
	case 1:
		send(1)
		send(0)
	default:
		gate := make(chan struct{})
		var both sync.WaitGroup
		both.Add(2)
		for i := range 2 {
			go func() { defer both.Done(); <-gate; send(i) }()
		}
		close(gate)
		both.Wait()
	}
	return answers
}

// decided reports whether this control's own decision was recorded. A cancel
// always is: it stops a moved job, and finds a stopped job already stopping.
func decided(a controlAnswer) bool {
	switch a.kind {
	case ctlMove:
		return a.move.Refusal == "" && a.move.Action.State == seam.JobActionDetached
	case ctlDeadline, ctlTurnStop:
		return a.fence.Applied
	}
	return a.err == nil
}

// refusedFor names the control a refused answer says decided first. A fence
// says it in its Refusal; a move's refusal names a cancel and a stopped turn
// alike, as the person is told the same thing for both.
func refusedFor(a controlAnswer) string {
	if a.kind == ctlMove {
		switch a.move.Refusal {
		case seam.JobDetachRefusedDeadline:
			return ctlDeadline
		case seam.JobDetachRefusedCancel:
			return ctlCancel + "|" + ctlTurnStop
		case seam.JobDetachRefusedMoved:
			return ctlMove
		}
		return "unnamed " + string(a.move.Refusal)
	}
	switch a.fence.Refusal {
	case seam.JobFenceRefusedMoved:
		return ctlMove
	case seam.JobFenceRefusedDeadline:
		return ctlDeadline
	case seam.JobFenceRefusedParent:
		return ctlTurnStop
	case seam.JobFenceRefusedCancel:
		return ctlCancel
	}
	return "unnamed " + string(a.fence.Refusal)
}

// receiptFor is the decision a refused control's INFO receipt must name.
func receiptFor(winner string) seam.JobFenceRefusal {
	switch winner {
	case ctlMove:
		return seam.JobFenceRefusedMoved
	case ctlDeadline:
		return seam.JobFenceRefusedDeadline
	case ctlTurnStop:
		return seam.JobFenceRefusedParent
	}
	return seam.JobFenceRefusedCancel
}

// hasReceipt reports whether an INFO receipt for this job names the decision.
func (r *controlRig) hasReceipt(job seam.OpaqueID, msg string, decision seam.JobFenceRefusal) bool {
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "level=INFO") && strings.Contains(line, msg) && strings.Contains(line, "job_id="+string(job)) &&
			strings.Contains(line, "decision="+string(decision)) {
			return true
		}
	}
	return false
}

func names(refused, winner string) bool {
	for _, name := range strings.Split(refused, "|") {
		if name == winner {
			return true
		}
	}
	return false
}

// describeErr prints the whole cause chain, not just the outer message.
func describeErr(err error) string {
	parts := []string{}
	for ; err != nil; err = errors.Unwrap(err) {
		parts = append(parts, err.Error())
	}
	return strings.Join(parts, " <- ")
}

// waits counts the controls that waited out a busy jobs home, and the longest.
func (r *controlRig) waits() (count int, longest int64) {
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if !strings.Contains(line, "job control write waited") {
			continue
		}
		count++
		var ms int64
		if at := strings.Index(line, "wait_ms="); at >= 0 {
			_, _ = fmt.Sscanf(line[at:], "wait_ms=%d", &ms)
		}
		longest = max(longest, ms)
	}
	return count, longest
}

// sample returns the last log line carrying this message, without its time.
func (r *controlRig) sample(msg string) string {
	found := ""
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "msg=\""+msg+"\"") {
			found = line
		}
	}
	if at := strings.Index(found, " level="); at >= 0 {
		found = found[at+1:]
	}
	return found
}

// warnings returns the log lines for this job at WARN or above.
func (r *controlRig) warnings(job seam.OpaqueID) string {
	var out []string
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "job_id="+string(job)) && (strings.Contains(line, "level=WARN") || strings.Contains(line, "level=ERROR")) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
