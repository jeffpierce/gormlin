package goalruntime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type coldChildWakeFixture struct {
	Goal       seam.OpaqueID
	Coordinate seam.ConversationCoordinate
	Wake       seam.WakeAdmission
}

// Separate test processes discard process-local inbox state between phases.
// Every phase uses an isolated data root and no provider/network action.
func TestChildWakeRecoveryColdProcess(t *testing.T) {
	phase := os.Getenv("GORMLIN_CHILD_WAKE_PHASE")
	if phase != "" {
		childWakeColdPhase(t, phase)
		return
	}
	for _, terminal := range []string{"withdraw", "claim"} {
		t.Run(terminal, func(t *testing.T) {
			root := t.TempDir()
			queue := "queue"
			if terminal == "claim" {
				queue = "queue_kill"
			}
			for _, step := range []string{queue, terminal, "check_" + terminal} {
				cmd := exec.Command(os.Args[0], "-test.run=^TestChildWakeRecoveryColdProcess$", "-test.count=1")
				cmd.Env = append(os.Environ(), "GORMLIN_CHILD_WAKE_PHASE="+step, "GORMLIN_CHILD_WAKE_ROOT="+root)
				hideChildWakeProcess(cmd)
				if step == "queue_kill" {
					killAfterDurableWake(t, cmd)
					continue
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("phase %s: %v\n%s", step, err, out)
				}
			}
		})
	}
}

func childWakeColdPhase(t *testing.T, phase string) {
	t.Helper()
	ctx, root := context.Background(), os.Getenv("GORMLIN_CHILD_WAKE_ROOT")
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err = c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	g := goals.NewStore(h, originalTarget{}, nil)
	r := New(g, nil)
	fixturePath := filepath.Join(root, "fixture.json")
	if phase == "queue" || phase == "queue_kill" {
		fixture := createQueuedChildWake(t, ctx, h, c, g)
		raw, err := json.Marshal(fixture)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(fixturePath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if phase == "queue_kill" {
			// The queued wake is still the goal's after a progress report and a crash (gormlin_bugs:221).
			reportChildWakeProgress(t, r, seam.GoalReceipt{GoalID: fixture.Goal, Revision: 1})
			fmt.Fprintln(os.Stdout, "DURABLE_WAKE_READY")
			<-time.After(25 * time.Second)
		}
		return
	}
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var fixture coldChildWakeFixture
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	candidates, err := g.PendingChildJobWakes(ctx)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("saved candidate: %+v %v", candidates, err)
	}
	err = r.recoverChildJobWake(ctx, ctx, c, candidates[0], nil)
	if strings.HasPrefix(phase, "check_") {
		want := "settled"
		if phase == "check_claim" {
			want = "claimed"
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s evidence: %v", want, err)
		}
		if _, found := c.ReadInboxItem(fixture.Wake.WorkOriginID); found {
			t.Fatal("terminal wake was republished")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.ReadPendingWakes(ctx, fixture.Coordinate.StandingAgentID, fixture.Coordinate.ConversationID, 0, 20)
	if err != nil || len(page.Wakes) != 1 {
		t.Fatalf("restored page: %+v %v", page, err)
	}
	wake := page.Wakes[0].Admission
	if wake.WorkOriginID != fixture.Wake.WorkOriginID || wake.CommandID != fixture.Wake.CommandID || wake.OperationID != fixture.Wake.OperationID || wake.ReceiptID != fixture.Wake.ReceiptID {
		t.Fatalf("wake identity changed: %+v %+v", wake, fixture.Wake)
	}
	if phase == "withdraw" {
		_, err = c.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: fixture.Coordinate.ConversationID}, ItemID: wake.WorkOriginID, ExpectedRevision: 1}, true)
	} else {
		batch, claimErr := c.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: "operation", Conversation: fixture.Coordinate}, 0)
		err = claimErr
		if err == nil && (len(batch.Items) != 1 || batch.Items[0].ItemID != wake.WorkOriginID) {
			t.Fatalf("exact wake was not claimed: %+v", batch)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Only this test's own child is terminated, after its retained wake and
// fixture identity are written and the child explicitly reports readiness.
func killAfterDurableWake(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if scanner.Text() == "DURABLE_WAKE_READY" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("child exited before durable wake readiness: %s", stderr.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("child did not report durable wake readiness")
	}
	if err = cmd.Process.Kill(); err != nil {
		_ = cmd.Wait()
		t.Fatalf("terminate isolated test child: %v", err)
	}
	_ = cmd.Wait()
}

func createQueuedChildWake(t *testing.T, ctx context.Context, h *homes.Homes, c *conversation.Store, g *goals.Store) coldChildWakeFixture {
	t.Helper()
	coord := seam.ConversationCoordinate{ConversationID: "goal-conversation", StandingAgentID: "goal-agent", HeadID: "head"}
	transcripts, err := conversation.NewTranscriptFiles(filepath.Join(os.Getenv("GORMLIN_CHILD_WAKE_ROOT"), "transcripts"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err = transcripts.AppendFact(ctx, string(coord.ConversationID), "root", conversation.ConversationRoot{StandingAgentID: string(coord.StandingAgentID), CreatedAt: now, AdmissionCoverageVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if err = transcripts.AppendFact(ctx, string(coord.ConversationID), "head", conversation.Head{ConversationID: string(coord.ConversationID), HeadID: string(coord.HeadID), CommittedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = transcripts.AppendFact(ctx, string(coord.ConversationID), "meta", conversation.ConversationMeta{Title: "Goal", TitleSource: "explicit", Revision: 1, RootID: string(coord.ConversationID)}); err != nil {
		t.Fatal(err)
	}
	spec := seam.GoalSpec{Objective: "wait", Target: seam.GoalTarget{StandingAgentID: coord.StandingAgentID, Original: coord}}
	created, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "parent", PrincipalID: "p", StandingAgentID: coord.StandingAgentID, ConversationID: coord.ConversationID, WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	job := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	body, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: seam.JobRecord{JobTarget: job}})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateRunning, Body: body}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := g.LinkGoalChildJobToParentOperation(ctx, "parent", job); err != nil || !found {
		t.Fatalf("link: %v %v", found, err)
	}
	d, err := g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "parent", OutstandingChildWork: []seam.OpaqueID{job.JobID}})
	if err != nil || d.Outcome != seam.GoalBoundaryAwaitChildren {
		t.Fatalf("await: %+v %v", d, err)
	}
	if _, found, err := g.RecordGoalChildJobOutcome(ctx, job, "completed", time.Now()); err != nil || !found {
		t.Fatalf("settle: %v %v", found, err)
	}
	if err = g.StartChildJobWake(ctx, created.GoalID, job); err != nil {
		t.Fatal(err)
	}
	d, err = g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryCommandID: job.JobID})
	if err != nil || d.ContinuationCommand == "" {
		t.Fatalf("decision: %+v %v", d, err)
	}
	identity := seam.WorkProducerIdentity{Kind: conversation.GoalCommandWorkProducerKind, ResourceID: "producer", PrincipalID: "p", StandingAgentID: coord.StandingAgentID, ConversationID: coord.ConversationID}
	producer, err := c.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: string(created.GoalID), CommandID: d.ContinuationCommand, ProducerRevision: 1, Source: coord, Destination: coord, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"), Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	wake, err := c.AdmitWake(ctx, producer, cmd, func(bindCtx context.Context, wake seam.WakeAdmission) error {
		return g.BindGoalContinuationInbox(bindCtx, seam.GoalContinuationInboxBinding{GoalID: created.GoalID, DecisionID: d.DecisionID, InboxItemID: wake.WorkOriginID})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = g.FinishChildJobWake(ctx, created.GoalID, job); err != nil {
		t.Fatal(err)
	}
	return coldChildWakeFixture{Goal: created.GoalID, Coordinate: coord, Wake: wake}
}
