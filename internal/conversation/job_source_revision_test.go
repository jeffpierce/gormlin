package conversation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type jobSourceUsageFixture struct{ view seam.UsageAttemptView }

func (f jobSourceUsageFixture) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	if len(ids) == 1 && ids[0] == f.view.Attribution.AttemptID {
		return []seam.UsageAttemptView{f.view}, nil
	}
	return nil, nil
}
func (f jobSourceUsageFixture) AttemptsByOperation(_ context.Context, _ seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, nil
}

func TestJobSourceQualificationWithoutOldConfiguration(t *testing.T) {
	ctx := context.Background()
	const revision = 987654321
	if _, err := config.ReadActiveRevision(ctx, revision); err == nil {
		t.Fatal("fixture requires the accepted revision to be unavailable")
	}
	selectedBinding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
		RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	metadata := seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "payer"}
	acceptedMetadata := metadata
	acceptedMetadata.BillingLaneID = "accepted-payer"
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "job-source-revision-op", ConfigRevision: seam.ConfigRevisionInt(revision)},
		CommandID: "command", ReceiptID: "receipt", MessageID: "message", ConversationID: "conversation", StandingAgentID: "agent",
		ConversationHeadID: "head", ExpectedConversationGeneration: 2, State: seam.AcceptanceAccepted,
		SelectedBinding:  selectedBinding,
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{Metadata: acceptedMetadata, CredentialReferenceID: "accepted-credential", CredentialGeneration: 2}}
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conversation", Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}}}
	if err := admitDispatchIntent(dispatchIntent{OperationID: string(accepted.OperationID), Accepted: accepted, Origin: origin}); err != nil {
		t.Fatal(err)
	}
	RecordToolStarted(accepted.OperationID, "tool")
	usageSource.mu.Lock()
	previous := usageSource.source
	usageSource.source = jobSourceUsageFixture{seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: "attempt", OperationID: accepted.OperationID,
		SelectedBinding: selectedBinding, Metadata: metadata, CredentialReferenceID: "credential", CredentialGeneration: 3}}}
	usageSource.mu.Unlock()
	t.Cleanup(func() {
		usageSource.mu.Lock()
		usageSource.source = previous
		usageSource.mu.Unlock()
		ForgetOperation(accepted.OperationID)
		journal.mu.Lock()
		delete(journal.intents, string(accepted.OperationID))
		journal.mu.Unlock()
	})
	producer := seam.JobProducer{PrincipalID: "principal", OperationID: accepted.OperationID, UsageAttemptID: "attempt", ToolCallID: "tool",
		ConversationID: "conversation", StandingAgentID: "agent", ConfigRevision: accepted.ConfigRevision, Origin: &origin}
	var logs bytes.Buffer
	store := &Store{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	qualified, parent, err := store.QualifyJobProducer(ctx, producer)
	if err != nil || !reflect.DeepEqual(qualified, producer) || parent.RouteModel != nil ||
		parent.Binding.CredentialReferenceID != "credential" || parent.Binding.BillingLaneID != "payer" ||
		parent.UsageAttemptID != "attempt" || parent.ConfigRevision.String() != "987654321" {
		t.Fatalf("usage-derived legacy authority changed or refused: producer=%+v parent=%+v err=%v", qualified, parent, err)
	}
	producer.ToolCallID = "other-tool"
	if _, _, err = store.QualifyJobProducer(ctx, producer); err == nil {
		t.Fatal("unobserved tool call accepted")
	}
	if !strings.Contains(logs.String(), "conversation.job_source.legacy_usage_authority") || !strings.Contains(logs.String(), "level=INFO") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("accepted usage/snapshot difference lacks INFO receipt: %s", logs.String())
	}
	producer.ToolCallID = "tool"
	usageSource.mu.Lock()
	usageSource.source = jobSourceUsageFixture{seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: "attempt", OperationID: accepted.OperationID,
		SelectedBinding: seam.BindingCoordinate{ModelBindingID: "other-binding", AccountID: "other-account", RouteInstanceID: "other-route", RouteTypeID: "other-type",
			RouteGeneration: 1, VendorModelID: "other-model", ExecutionMode: seam.ExecutionModeOrdinary}, Metadata: metadata, CredentialReferenceID: "credential", CredentialGeneration: 3}}}
	usageSource.mu.Unlock()
	if _, _, err = store.QualifyJobProducer(ctx, producer); err == nil {
		t.Fatal("usage binding from another route/account/model produced a hybrid job binding")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "job_source_binding_mismatch" || !strings.Contains(typed.Message, "differs from the accepted binding") {
			t.Fatalf("binding mismatch cause/message: %#v (%v)", typed, err)
		}
	}
	if !strings.Contains(logs.String(), "conversation.job_source.binding_mismatch") || !strings.Contains(logs.String(), "cause=job_source_binding_mismatch") ||
		!strings.Contains(logs.String(), "accepted_binding_id=binding") || !strings.Contains(logs.String(), "usage_binding_id=other-binding") {
		t.Fatalf("binding mismatch lacks both binding ids in warning: %s", logs.String())
	}
}

func TestLegacyJobSourceRetainsKnownEvidenceWithoutSourceRow(t *testing.T) {
	selected := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 2, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	metadata := seam.UsageBindingMetadata{BillingLaneID: "payer"}
	accepted := seam.Accepted{SelectedBinding: selected, ProviderSnapshot: &seam.AcceptedProviderSnapshot{Metadata: metadata, CredentialReferenceID: "credential", CredentialGeneration: 3}}
	usage := seam.UsageAttribution{SelectedBinding: selected, Metadata: metadata, CredentialReferenceID: "credential", CredentialGeneration: 3}
	binding, err := legacyJobSourceBinding(accepted, usage)
	if err != nil || binding.CredentialSourceID != "" || binding.CredentialReferenceID != "credential" || binding.BillingLaneID != "payer" {
		t.Fatalf("legacy source evidence = %+v, %v", binding, err)
	}
	command := seam.WakeCreateCommand{InboxOrigin: "job", Binding: binding}
	if !validWakeSelection(command) {
		t.Fatal("job source without an unrecorded source row was refused")
	}
	item, err := prepareWakeInbox(seam.WorkProducerIdentity{}, command, seam.WakeAdmission{}, seam.ConversationCoordinate{})
	if err != nil || item.item.Send.ExpectedBinding == nil || item.item.Send.ExpectedBinding.BillingLaneID != "payer" || item.item.Send.ExpectedCredentialReference != "credential" {
		t.Fatalf("job inbox lost expected payer: %+v %v", item, err)
	}
	command.InboxOrigin = "wake"
	if validWakeSelection(command) {
		t.Fatal("non-job wake accepted an incomplete binding")
	}
	usage.Metadata.BillingLaneID = "other"
	usage.CredentialReferenceID = "usage-credential"
	usage.CredentialGeneration = 4
	usageBinding, err := legacyJobSourceBinding(accepted, usage)
	if err != nil || usageBinding.BillingLaneID != "other" || usageBinding.CredentialReferenceID != "usage-credential" {
		t.Fatalf("legacy usage authority was refused or replaced by the accepted snapshot: binding=%+v err=%v", usageBinding, err)
	}
	retained, live := seam.JobParent{Binding: binding}, seam.JobParent{Binding: binding}
	retained.Binding.CredentialSourceID = "retained-source"
	if !sameLiveJobParent(retained, live) || retained.Binding.CredentialSourceID != "retained-source" {
		t.Fatal("retained source was lost or rejected")
	}
	live.Binding.BillingLaneID = "other"
	if sameLiveJobParent(retained, live) {
		t.Fatal("different payer matched retained parent")
	}
}
