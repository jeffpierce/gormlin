package dag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"

	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reviewProbe struct {
	*retryFixture
	git   *offerFixture
	base  string
	sends map[seam.OpaqueID]reviewProbeSend
}
type reviewProbeSend struct {
	command  seam.SendCommand
	accepted seam.Accepted
}

func newReviewProbe(t *testing.T, withReviewer bool) *reviewProbe {
	t.Helper()
	f := newRetryFixture(t)
	g := &offerFixture{t: t, repo: t.TempDir()}
	g.git(g.repo, "init", "--quiet", "-b", "main")
	g.git(g.repo, "commit", "--quiet", "--allow-empty", "-m", "review repro base")
	f.s.SetWorktreeOfferer(review.NewStore(f.h, nil, f.s.log))
	err := f.s.mutate(f.run, func(r *runDoc) error {
		r.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: g.repo}}
		if withReviewer {
			builder := r.task("task")
			spec := builder.Spec
			spec.Key, spec.Title, spec.Reviews, spec.Instructions = "inspect", "Inspect", "task", "review the changes"
			spec.DependsOn = []string{"task"}
			r.Tasks = append(r.Tasks, &taskDoc{ID: "inspect", Key: "inspect", Spec: spec, State: "pending", Binding: builder.Binding})
			r.task("after").Spec.DependsOn = []string{"inspect"}
			r.Edges = []edgeDoc{{Parent: "task", Child: "inspect"}, {Parent: "inspect", Child: "after"}}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return &reviewProbe{f, g, g.git(g.repo, "rev-parse", "HEAD"), make(map[seam.OpaqueID]reviewProbeSend)}
}

func (p *reviewProbe) attempt(task seam.OpaqueID, ordinal int) *attemptDoc {
	p.t.Helper()
	run, err := p.state()
	if err != nil {
		p.t.Fatal(err)
	}
	got := run.task(task)
	if len(got.Attempts) != ordinal {
		p.t.Fatalf("task %s attempts=%d want %d, state=%s reason=%s", task, len(got.Attempts), ordinal, got.State, got.Reason)
	}
	a := run.currentAttempt(got)
	if a.Admission == nil || a.Worktree == nil {
		p.t.Fatalf("task %s not admitted: %+v", task, a)
	}
	return a
}

func (p *reviewProbe) advance() {
	p.t.Helper()
	if _, err := p.s.Advance(p.ctx, p.run, 1); err != nil {
		p.t.Fatal(err)
	}
}

// Resolve the real enrolled work's dispatch plan and inspect the SendCommand
// that the conversation authority prepares for MessageAuthority.
func (p *reviewProbe) input(a *attemptDoc) string {
	p.t.Helper()
	producer := p.producer()
	c := p.s.conversations
	snapshot, err := c.ReadWorkExecution(p.ctx, producer, a.Admission.WorkOriginID)
	if err != nil {
		p.t.Fatal(err)
	}
	plan, err := c.PrepareWorkExecutionPlan(p.ctx, producer, seam.WorkExecutionPlanRequest{
		WorkOriginID: a.Admission.WorkOriginID, ProducerRevision: a.Admission.ProducerRevision,
		Target: snapshot.CurrentTarget, ExpectedConfigRevision: uint64(p.auth.Current().Revision),
	})
	if err != nil {
		p.t.Fatal(err)
	}
	dispatch, err := c.NewWorkDispatch(producer, p.endpoint, plan)
	if err != nil {
		p.t.Fatal(err)
	}
	send, previous, err := dispatch.Prepare(p.ctx)
	if err != nil || previous != nil {
		p.t.Fatalf("prepare send: replay=%+v error=%v", previous, err)
	}
	choice := *a.Admission.RouteModel
	metadata, err := config.RouteModelMetadata(p.auth.Current().Config, choice.RouteModelIntent)
	if err != nil {
		p.t.Fatal(err)
	}
	accepted := seam.Accepted{Envelope: send.Envelope, ReceiptID: seam.NewOpaqueID(), CommandID: send.CommandID,
		StandingAgentID: send.StandingAgentID, ConversationID: send.ConversationID, ConversationHeadID: send.ConversationHeadID,
		ExpectedConversationGeneration: send.ExpectedConversationGeneration, MessageID: send.MessageID, MessageGeneration: send.MessageGeneration,
		State: seam.AcceptanceAccepted, SelectedRouteModel: &choice, SelectedBinding: choice.BindingProjection(),
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration, Metadata: metadata},
	}
	accepted.SchemaVersion, accepted.OperationID, accepted.CreatedAt = seam.SchemaAccepted, seam.NewOpaqueID(), time.Now().UTC()
	accepted.Causal.CommandID = send.CommandID
	if previous, err = dispatch.BeginWorkDispatch(p.ctx, send, accepted); err != nil || previous != nil {
		p.t.Fatalf("dispatch: %+v %v", previous, err)
	}
	if err = c.MarkDispatchStarted(p.ctx, accepted.OperationID); err != nil {
		p.t.Fatal(err)
	}
	p.sends[a.ID] = reviewProbeSend{send, accepted}
	var input []string
	for _, b := range send.Input.Blocks {
		input = append(input, b.Text)
	}
	return strings.Join(input, "\n")
}

// Simulate a provider outcome at the transcript owner, then let the real
// child result capture and DAG reconciliation observe it.
func (p *reviewProbe) finish(task seam.OpaqueID, a *attemptDoc, decision, reasons string) {
	p.t.Helper()
	if _, found := p.sends[a.ID]; !found {
		p.input(a)
	}
	sent := p.sends[a.ID]
	c := p.s.conversations
	if decision != "" {
		actor := seam.LiveControlActor{OperationID: sent.accepted.OperationID, StandingAgentID: sent.accepted.StandingAgentID,
			ConfigRevision: sent.accepted.ConfigRevision, ToolCallID: "verdict", Origin: *sent.command.Origin}
		if _, err := p.s.LogReviewVerdict(p.ctx, actor, decision, reasons); err != nil {
			p.t.Fatal(err)
		}
	}
	res := seam.Result{Envelope: sent.accepted.Envelope, StandingAgentID: sent.accepted.StandingAgentID,
		ConversationID: sent.accepted.ConversationID, ConversationHeadID: sent.accepted.ConversationHeadID,
		ConversationGeneration: sent.accepted.ExpectedConversationGeneration, MessageID: sent.accepted.MessageID, MessageGeneration: sent.accepted.MessageGeneration,
		ReceiptID: seam.NewOpaqueID(), ActualBinding: &sent.accepted.SelectedBinding, ActualRouteModel: sent.accepted.SelectedRouteModel,
		Outcome: seam.OutcomeCompleted}
	response := seam.TextContent("Finished the review repro step.")
	res.Response = &response
	res.SchemaVersion = seam.SchemaResult
	receipt := seam.Receipt{Envelope: res.Envelope, ReceiptID: res.ReceiptID, CommandID: sent.command.CommandID, Outcome: res.Outcome,
		ActualBinding: res.ActualBinding, ActualRouteModel: res.ActualRouteModel}
	if _, err := c.CommitCompleted(p.ctx, res, receipt, sent.command.Input); err != nil {
		p.t.Fatal(err)
	}
	producer := p.producer()
	sources, err := c.ReadChildOutcomeSources(p.ctx, producer, a.WorkOriginID, "", 10)
	if err != nil || len(sources.Sources) != 1 {
		p.t.Fatalf("outcome sources: %+v, %v", sources, err)
	}
	if _, err = c.CaptureChildResult(p.ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(),
		ProducerRevision: a.Admission.ProducerRevision, ChildWorkOriginID: a.WorkOriginID, Source: sources.Sources[0].Source}); err != nil {
		p.t.Fatal(err)
	}
	if err = p.s.Reconcile(p.ctx, p.run); err != nil {
		p.t.Fatal(err)
	}
}

func (p *reviewProbe) commit(a *attemptDoc, file string) string {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(a.Worktree.Path, file), []byte("independent repro\n"), 0600); err != nil {
		p.t.Fatal(err)
	}
	p.git.git(a.Worktree.Path, "add", "--", file)
	p.git.git(a.Worktree.Path, "commit", "--quiet", "-m", "repro commit")
	return p.git.git(a.Worktree.Path, "rev-parse", "HEAD")
}

func (p *reviewProbe) command(action seam.DAGTaskAction, target seam.OpaqueID, id, choice, reason string) seam.DAGTaskCommand {
	return seam.DAGTaskCommand{Endpoint: p.endpoint, RunID: p.run, TaskID: target, CommandID: seam.OpaqueID(id), Action: action, RetryChoice: choice, Reason: reason}
}

func (p *reviewProbe) control(cmd seam.DAGTaskCommand) seam.DAGMutation {
	p.t.Helper()
	res, err := p.s.ControlDAG(p.ctx, cmd)
	if err != nil {
		p.t.Fatal(err)
	}
	return res
}

func (p *reviewProbe) review(ordinal int, reason string) {
	p.t.Helper()
	p.advance()
	a := p.attempt("inspect", ordinal)
	p.finish("inspect", a, "reject", reason)
}
