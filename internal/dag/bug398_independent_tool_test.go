package dag

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// This is the plain-retry branch of the production DAG service's control
// router. ExecuteQueuedRetry below drives the real store's queued admission.
type reviewProbeQueuedControl struct{ *Store }

func (c reviewProbeQueuedControl) ControlDAG(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	return c.QueuePlainRetry(ctx, cmd)
}

func RunReview398ToolRetry(t *testing.T, makeHandler func(context.Context, *conversation.Store, seam.DAGControl, seam.SurfaceEndpoint, func(context.Context) (config.Snapshot, error)) tools.RichHandler) {
	p := newReviewProbe(t, false)
	old, _ := p.admit("task")
	p.restartInterrupted(old)
	p.s.acceptedCaller = nil
	c := p.s.conversations
	attach, err := c.CurrentSendAttachment(p.ctx, p.endpoint, p.parent.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	origin := &seam.AcceptedOrigin{AttachmentCoordinate: attach, Kind: seam.WriterKindLocalGUI}
	rev := seam.ConfigRevisionInt(int64(p.auth.Current().Revision))
	send := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand, ConfigRevision: rev},
		CommandID: seam.NewOpaqueID(), StandingAgentID: p.parent.StandingAgentID, ConversationID: p.parent.ConversationID,
		ConversationHeadID: p.parent.HeadID, ExpectedConversationGeneration: p.parent.Generation,
		MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration, Origin: origin, Input: seam.TextContent("resume the interrupted task")}
	accepted := seam.Accepted{Envelope: send.Envelope, ReceiptID: seam.NewOpaqueID(), CommandID: send.CommandID, State: seam.AcceptanceAccepted,
		StandingAgentID: send.StandingAgentID, ConversationID: send.ConversationID, ConversationHeadID: send.ConversationHeadID,
		ExpectedConversationGeneration: send.ExpectedConversationGeneration, MessageID: send.MessageID, MessageGeneration: send.MessageGeneration}
	accepted.SchemaVersion, accepted.OperationID, accepted.CreatedAt = seam.SchemaAccepted, seam.NewOpaqueID(), time.Now().UTC()
	if err := c.BeginDispatch(p.ctx, send, accepted); err != nil {
		t.Fatal(err)
	}
	callID := "retry-with-text"
	conversation.RecordToolStarted(accepted.OperationID, callID)
	t.Cleanup(func() { conversation.ForgetOperation(accepted.OperationID) })
	ctx := tools.WithExecutionContext(p.ctx, tools.ExecutionContext{OperationID: accepted.OperationID,
		ToolCallID: callID, AcceptedOrigin: origin, StandingAgentID: accepted.StandingAgentID, ConfigRevision: rev})
	handler := makeHandler(p.ctx, c, reviewProbeQueuedControl{p.s}, p.endpoint, func(context.Context) (config.Snapshot, error) { return p.auth.Current(), nil })
	prefix := "plain retry direction marker "
	text := prefix + strings.Repeat("界", 1400)
	raw, err := json.Marshal(map[string]string{"action": "retry", "run_id": string(p.run), "task_id": "task", "text": text})
	if err != nil {
		t.Fatal(err)
	}
	call := tools.ToolCall{ID: callID, Name: "dag", Arguments: raw}
	if _, err := handler(ctx, call); err != nil {
		t.Fatal(err)
	}
	run, err := p.state()
	if err != nil {
		t.Fatal(err)
	}
	q := run.task("task").QueuedRetry
	if q == nil {
		t.Fatal("tool retry did not queue a Store retry")
	}
	if len(q.By.Reason) > 4096 || !utf8.ValidString(q.By.Reason) || !strings.HasPrefix(text, q.By.Reason) || !strings.HasPrefix(q.By.Reason, prefix) {
		t.Fatalf("ruling limit or boundary wrong: len=%d valid=%v", len(q.By.Reason), utf8.ValidString(q.By.Reason))
	}
	if err := p.s.ExecuteQueuedRetry(p.ctx, QueuedRetryKey{RunID: p.run, TaskID: "task", CommandID: q.CommandID}); err != nil {
		t.Fatal(err)
	}
	if _, err := handler(ctx, call); err != nil {
		t.Fatal(err)
	}
	a := p.attempt("task", 2)
	if input := p.input(a); strings.Count(input, q.By.Reason) != 1 || !strings.Contains(input, "Orchestrator ruling on this retry (ruled by the agent that started this run at ") {
		t.Errorf("plain retry input label/count failed for attempt %s", a.ID)
	}
	if logged := p.logs.String(); strings.Contains(logged, prefix) || !strings.Contains(logged, "kind=orchestrator_retry_ruling") {
		t.Errorf("retry log exposed text or omitted the input receipt")
	}
}

func TestIndependent398FoldRerunAndAccept(t *testing.T) {
	p := newReviewProbe(t, true)
	if err := p.s.mutate(p.run, func(r *runDoc) error {
		worker := r.task("task")
		spec := worker.Spec
		spec.Key, spec.Title = "setup", "Setup"
		worker.State, worker.Spec.DependsOn = "pending", []string{"setup"}
		r.Tasks = append(r.Tasks, &taskDoc{ID: "setup", Key: "setup", State: "ready", Spec: spec, Binding: worker.Binding})
		r.Edges = append(r.Edges, edgeDoc{Parent: "setup", Child: "task"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p.advance()
	setup := p.attempt("setup", 1)
	setupTip := p.commit(setup, "setup-a.txt")
	p.finish("setup", setup, "", "")
	p.advance()
	builder := p.attempt("task", 1)
	if builder.Worktree.StartCommit != setupTip {
		t.Fatalf("dependent missed predecessor: %+v", builder.Worktree)
	}
	oldTip := p.commit(builder, "own.txt")
	p.finish("task", builder, "", "")
	p.advance()
	firstReviewer := p.attempt("inspect", 1)
	p.finish("inspect", firstReviewer, "", "")
	rerun := p.control(p.command(seam.DAGActionRetryAt, "inspect", "no-verdict", "rerun", "read the evidence and give a verdict"))
	if rerun.Disposition != "retry_queued" {
		t.Fatalf("rerun disposition = %s", rerun.Disposition)
	}
	if err := p.s.ExecuteQueuedRetry(p.ctx, QueuedRetryKey{RunID: p.run, TaskID: "inspect", CommandID: rerun.CommandID}); err != nil {
		t.Fatal(err)
	}
	secondReviewer := p.attempt("inspect", 2)
	input := p.input(secondReviewer)
	if strings.Count(input, "read the evidence and give a verdict") != 1 {
		t.Errorf("rerun ruling missing: %q", input)
	}
	p.finish("inspect", secondReviewer, "reject", "run a follow-up")
	newTip := p.commit(setup, "setup-b.txt")
	p.control(p.command(seam.DAGActionRetryAt, "task", "fold-retry", "pinned", "take current predecessor"))
	p.advance()
	secondBuilder := p.attempt("task", 2)
	wt := secondBuilder.Worktree
	actual := p.git.git(wt.Path, "rev-parse", "HEAD")
	if actual != newTip || wt.PreviousTip != oldTip || wt.StartChoice != "computed_start" {
		t.Fatalf("ancestry selected HEAD=%s previous=%s choice=%s, want HEAD=%s previous=%s", actual, wt.PreviousTip, wt.StartChoice, newTip, oldTip)
	}
	p.commit(secondBuilder, "own-b.txt")
	p.finish("task", secondBuilder, "", "")
	p.review(3, "second hold")
	p.control(p.command(seam.DAGActionAcceptAnyway, "task", "accept-held", "", "accept decision marker"))
	run, err := p.state()
	if err != nil || run.task("task").State != "completed" || run.task("inspect").State != "completed" || run.task("after").State != "ready" {
		t.Fatalf("operator accept did not unblock dependent: %+v %v", run, err)
	}
	p.advance()
	after := p.attempt("after", 1)
	if got := p.git.git(after.Worktree.Path, "rev-parse", "HEAD"); got != p.git.git(secondBuilder.Worktree.Path, "rev-parse", "HEAD") {
		t.Fatalf("accepted dependent did not start from folded predecessor tip: %s", got)
	}
}
