package conversation

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type legacyPolicyUsageFixture map[seam.OpaqueID]seam.UsageAttemptView

type legacyPolicyEndDuringRead struct {
	inner legacyPolicyUsageFixture
	end   func()
}

func (f legacyPolicyEndDuringRead) AttemptsByID(ctx context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	views, err := f.inner.AttemptsByID(ctx, ids)
	f.end()
	return views, err
}
func (legacyPolicyEndDuringRead) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, nil
}

func (f legacyPolicyUsageFixture) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	var out []seam.UsageAttemptView
	for _, id := range ids {
		if view, ok := f[id]; ok {
			out = append(out, view)
		}
	}
	return out, nil
}
func (legacyPolicyUsageFixture) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, nil
}

func TestLegacyPolicyProviderAndJobSourceFollowOriginalPark(t *testing.T) {
	ctx := context.Background()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "legacy-policy-operation", ConfigRevision: seam.ConfigRevisionInt(1)},
		State: seam.AcceptanceAccepted, CommandID: "command", ReceiptID: "receipt", ConversationID: "conversation", ConversationHeadID: "head",
		ExpectedConversationGeneration: 2, MessageID: "message", MessageGeneration: 1, StandingAgentID: "agent", SelectedBinding: binding}
	authClass := "api-key"
	original := seam.UsageAttribution{AttemptID: "original-park", OperationID: accepted.OperationID, CommandID: accepted.CommandID,
		ConversationID: accepted.ConversationID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration,
		MessageID: accepted.MessageID, MessageGeneration: accepted.MessageGeneration, StandingAgentID: accepted.StandingAgentID,
		SelectedBinding: binding, CredentialReferenceID: "credential", CredentialGeneration: 1, EffectiveAuthSource: &authClass,
		Metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "payer", IntendedClass: "metered", ConfiguredAuthSource: "api-key"}}
	renewed := original
	renewed.AttemptID, renewed.CredentialGeneration, renewed.SelectedBinding.RouteGeneration = "renewed-park", 2, 3
	linked := seam.UsageAttemptView{Attribution: renewed, PolicyAuthorization: &seam.PolicyAdmissionAuthorization{SourceParkID: original.AttemptID, RulingCommandID: "ruling",
		Provider: &seam.PolicyProviderContinuation{SourceParkID: original.AttemptID, RulingCommandID: "ruling"}}}
	fixtures := legacyPolicyUsageFixture{original.AttemptID: {Attribution: original}, renewed.AttemptID: linked}
	usageSource.mu.Lock()
	previous := usageSource.source
	usageSource.source = fixtures
	usageSource.mu.Unlock()
	t.Cleanup(func() { usageSource.mu.Lock(); usageSource.source = previous; usageSource.mu.Unlock() })
	store := &Store{log: slog.New(slog.DiscardHandler)}
	policyHolds.mu.Lock()
	policyHolds.holds[renewed.AttemptID] = &policyHold{id: renewed.AttemptID, operation: accepted.OperationID, state: "parked", accepted: &accepted, usage: linked}
	policyHolds.mu.Unlock()
	t.Cleanup(func() { policyHolds.mu.Lock(); delete(policyHolds.holds, renewed.AttemptID); policyHolds.mu.Unlock() })
	actual := renewed
	actual.AttemptID = "actual-attempt"
	if err := store.QualifyPolicyProviderRuntime(ctx, actual, seam.ConfigRevisionInt(9), seam.NativeHomeAffinity{}); err != nil {
		t.Fatalf("same original provider with refreshed generations refused: %v", err)
	}
	for _, change := range []func(*seam.UsageAttribution){
		func(a *seam.UsageAttribution) { a.CredentialReferenceID = "different" },
		func(a *seam.UsageAttribution) { a.Metadata.BillingLaneID = "different" },
		func(a *seam.UsageAttribution) { a.SelectedBinding.RouteInstanceID = "different" },
		func(a *seam.UsageAttribution) { a.CommandID = "different" },
	} {
		bad := actual
		change(&bad)
		if err := store.QualifyPolicyProviderRuntime(ctx, bad, seam.ConfigRevisionInt(9), seam.NativeHomeAffinity{}); err == nil {
			t.Fatal("changed provider identity was accepted")
		}
	}
	delete(fixtures, original.AttemptID)
	if err := store.QualifyPolicyProviderRuntime(ctx, actual, seam.ConfigRevisionInt(9), seam.NativeHomeAffinity{}); err == nil {
		t.Fatal("missing original parked attempt was accepted")
	}
	fixtures[original.AttemptID] = seam.UsageAttemptView{Attribution: original}
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: accepted.ConversationID, Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}}}
	if err := admitDispatchIntent(dispatchIntent{OperationID: string(accepted.OperationID), Accepted: accepted, Origin: origin}); err != nil {
		t.Fatal(err)
	}
	RecordToolStarted(accepted.OperationID, "tool")
	t.Cleanup(func() {
		ForgetOperation(accepted.OperationID)
		journal.mu.Lock()
		delete(journal.intents, string(accepted.OperationID))
		journal.mu.Unlock()
	})
	actualView := linked
	actualView.Attribution = actual
	fixtures[actual.AttemptID] = actualView
	producer := seam.JobProducer{PrincipalID: "principal", OperationID: accepted.OperationID, UsageAttemptID: actual.AttemptID,
		ToolCallID: "tool", ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID, ConfigRevision: accepted.ConfigRevision, Origin: &origin}
	_, parent, err := store.qualifyJobProducer(ctx, producer)
	if err != nil || parent.UsageAttemptID != actual.AttemptID || parent.Binding.CredentialReferenceID != original.CredentialReferenceID || parent.Binding.BillingLaneID != "payer" {
		t.Fatalf("producing attempt source lost: %+v %v", parent, err)
	}
	usageSource.mu.Lock()
	usageSource.source = legacyPolicyEndDuringRead{inner: fixtures, end: func() {
		policyHolds.mu.Lock()
		delete(policyHolds.holds, renewed.AttemptID)
		policyHolds.mu.Unlock()
	}}
	usageSource.mu.Unlock()
	if err := store.QualifyPolicyProviderRuntime(ctx, actual, seam.ConfigRevisionInt(9), seam.NativeHomeAffinity{}); err == nil {
		t.Fatal("a policy hold ended during evidence lookup was qualified")
	}
}

func TestLegacyPolicyNativeHomeRemainsUnproven(t *testing.T) {
	ctx := context.Background()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeNativeAgent}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: "operation"}, State: seam.AcceptanceAccepted, CommandID: "command", ConversationID: "conversation", ConversationHeadID: "head", StandingAgentID: "agent", MessageID: "message", SelectedBinding: binding}
	auth := "auth"
	usage := seam.UsageAttribution{AttemptID: "attempt", OperationID: accepted.OperationID, CommandID: accepted.CommandID,
		ConversationID: accepted.ConversationID, HeadID: accepted.ConversationHeadID, StandingAgentID: accepted.StandingAgentID, MessageID: accepted.MessageID, SelectedBinding: binding,
		CredentialReferenceID: "credential", CredentialGeneration: 1, EffectiveAuthSource: &auth,
		Metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "payer", IntendedClass: "class", ConfiguredAuthSource: "auth"}}
	if err := qualifyLegacyPolicyProvider(ctx, accepted, usage.AttemptID, seam.UsageAttemptView{Attribution: usage}, usage); err == nil {
		t.Fatal("native continuation accepted without original home evidence")
	}
}
