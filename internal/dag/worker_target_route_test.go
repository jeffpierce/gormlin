package dag

import (
	"github.com/jeffpierce/gormlin/internal/config"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkerReportRouteIgnoresHostRecordDisagreementAfterOriginLookup(t *testing.T) {
	f := newRetryFixture(t)
	attemptID, origin := f.admit("task")
	var admission seam.ChildAdmission
	if err := f.s.read(f.run, func(r *runDoc) error {
		task, attempt := r.attempt(attemptID)
		if task == nil || attempt == nil || attempt.Admission == nil {
			t.Fatal("accepted child admission missing")
		}
		admission = *attempt.Admission
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	producer := f.producer()
	command, err := f.s.conversations.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{
		WorkOriginID: origin, ProducerRevision: admission.ProducerRevision, Target: admission.Child,
		ExpectedConfigRevision: admission.ConfigRevision,
	})
	if err != nil {
		t.Fatalf("prepare accepted worker invocation: %v", err)
	}
	dispatch, err := f.s.conversations.NewWorkDispatch(producer, f.endpoint, command)
	if err != nil {
		t.Fatal(err)
	}
	send, _, err := dispatch.Prepare(f.ctx)
	if err != nil {
		t.Fatalf("prepare send: %v", err)
	}
	selected := admission.RouteModel
	if selected == nil {
		t.Fatal("accepted admission route model missing")
	}
	metadata, err := config.RouteModelMetadata(f.auth.Current().Config, selected.RouteModelIntent)
	if err != nil {
		t.Fatalf("provider route metadata: %v", err)
	}
	operation := seam.NewOpaqueID()
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation,
		CreatedAt: time.Now().UTC(), ConfigRevision: seam.ConfigRevisionInt(int64(selected.ConfigurationRevision))},
		ReceiptID: seam.NewOpaqueID(), CommandID: command.CommandID, ConversationID: command.Target.ConversationID,
		StandingAgentID: command.Target.StandingAgentID, ConversationHeadID: command.Target.HeadID,
		ExpectedConversationGeneration: command.Target.Generation, MessageID: send.MessageID,
		MessageGeneration: send.MessageGeneration, State: seam.AcceptanceAccepted,
		SelectedBinding: selected.BindingProjection(), SelectedRouteModel: selected,
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{Metadata: metadata,
			CredentialReferenceID: selected.CredentialReference, CredentialGeneration: selected.CredentialGeneration}}
	if _, err := dispatch.BeginWorkDispatch(f.ctx, send, accepted); err != nil {
		t.Fatalf("record accepted worker invocation: %v", err)
	}

	// The attempt and invocation still name the same origin. Only the saved DAG
	// admission's child coordinate and upstream tuple disagree with other host records.
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		_, attempt := r.attempt(attemptID)
		attempt.Admission.Child.ConversationID = "host-record-disagrees"
		attempt.Admission.Upstream.TaskID = "other-host-task"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.logs.Reset()
	f.s.log = slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	identity := *send.Origin
	actor := seam.LiveControlActor{OperationID: operation, ToolCallID: "worker-report", StandingAgentID: command.Target.StandingAgentID,
		ConfigRevision: seam.ConfigRevisionInt(int64(command.ExpectedConfigRevision)), Origin: identity}
	report, err := f.s.LogWorkerReport(f.ctx, actor, "completed", "work finished")
	if err != nil {
		t.Fatalf("host-record mismatch reached the worker: %v", err)
	}
	if report.Sequence != 1 || report.Text != "work finished" {
		t.Fatalf("report result: %+v", report)
	}
	if text := f.logs.String(); !strings.Contains(text, "level=INFO") || !strings.Contains(text, "receipt=true") ||
		!strings.Contains(text, "DAG worker scope records disagreed") || !strings.Contains(text, "cause=worker_child_scope") ||
		!strings.Contains(text, "effect=scope_comparison_ignored_after_origin_lookup") {
		t.Fatalf("ignored host mismatch cause was not logged as an INFO receipt: %s", text)
	}
	foreign := actor
	foreignOrigin := *actor.Origin.Work
	foreignOrigin.InvocationID = "foreign-invocation"
	foreignWork := actor.Origin
	foreignWork.Work = &foreignOrigin
	foreign.Origin = foreignWork
	if _, err := f.s.LogWorkerReport(f.ctx, foreign, "completed", "forged worker report"); err == nil {
		t.Fatal("a report with a foreign caller-claimed invocation was accepted")
	}
	if text := f.logs.String(); !strings.Contains(text, "cause=worker_origin_scope") || !strings.Contains(text, "effect=caller_identity_refused") || !strings.Contains(text, "DAG worker report refused") {
		t.Fatalf("foreign caller identity refusal lacks its cause: %s", text)
	}
}
