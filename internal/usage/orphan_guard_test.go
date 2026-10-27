package usage_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	_ "github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	usage "github.com/jeffpierce/gormlin/internal/usage"
)

func TestOrphanReleaseFencesUsageWithoutRefundingPossibleEffect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	l, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "orphan-usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conversationStore := conversation.NewStore(l, nil)
	conversationStore.SetHostProcessObserver(func(context.Context, seam.HostProcessIdentity) seam.HostProcessObservation {
		return seam.HostProcessObservation{State: "dead", Reason: "test_owner_exit", ObservedAt: time.Now().UTC()}
	})
	route, err := conversationStore.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := conversationStore.OpenEndpoint(ctx, "orphan-test-host")
	if err != nil {
		t.Fatal(err)
	}
	if err = conversationStore.RegisterEndpointProcess(ctx, endpoint, seam.HostProcessIdentity{MachineID: "test-machine", PID: 41001, CreationToken: "7001"}); err != nil {
		t.Fatal(err)
	}
	resumed, err := conversationStore.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "orphan-resume", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	attachment := seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: resumed.Attachment.AttachmentID, AttachmentRevision: resumed.Attachment.Revision, ConversationID: route.Target.ConversationID}
	binding, err := catalog.FirstBinding()
	if err != nil {
		t.Fatal(err)
	}
	account, err := catalog.AccountByID(string(binding.Coordinate.AccountID))
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Truncate(time.Second)
	input := seam.TextContent("orphan usage input")
	cmd := seam.SendCommand{CommandID: "orphan-command", StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID,
		ConversationHeadID: route.Target.HeadID, ExpectedConversationGeneration: route.Target.Generation, MessageID: "orphan-message",
		ModelBindingID: binding.Coordinate.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary, Input: input,
		Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: attachment}}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: "orphan-op", CreatedAt: stamp},
		CommandID: cmd.CommandID, StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID, ConversationHeadID: cmd.ConversationHeadID,
		ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, MessageID: cmd.MessageID, SelectedBinding: binding.Coordinate, State: seam.AcceptanceAccepted}
	if err = conversationStore.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}

	usageStore := usage.NewStore(l, nil)
	usageStore.SetDispatchGuard(conversation.GuardDispatchEffectTx)
	attribution := seam.UsageAttribution{AttemptID: "orphan-usage-attempt", OperationID: accepted.OperationID, ConversationID: cmd.ConversationID,
		HeadID: cmd.ConversationHeadID, RequestedBinding: binding.Coordinate, SelectedBinding: binding.Coordinate,
		Metadata:       seam.UsageBindingMetadata{VendorID: account.VendorID, BillingLaneID: account.BillingLaneID, IntendedClass: account.IntendedLane},
		ConfigRevision: seam.ConfigRevisionInt(1), AdmittedAt: stamp}
	if err = usageStore.BeginAttempt(ctx, attribution); err != nil {
		t.Fatal(err)
	}
	if err = usageStore.MarkEffect(ctx, attribution.AttemptID, seam.UsageEffect{ObservedAt: stamp.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	scope := seam.RequestLimitScope{AccountID: string(binding.Coordinate.AccountID), RouteInstanceID: string(binding.Coordinate.RouteInstanceID), ModelBindingID: string(binding.Coordinate.ModelBindingID), BillingLaneID: account.BillingLaneID, IntendedClass: account.IntendedLane}
	query := seam.RequestPolicyQuery{Scope: scope, WindowStart: stamp.Add(-time.Minute), WindowEnd: stamp.Add(time.Hour)}
	before, err := usageStore.PolicySummary(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if before.PossibleEffect != 1 || before.Occupied != 1 {
		t.Fatalf("possible effect was not retained before release: %+v", before)
	}

	inspection, err := conversationStore.InspectOrphan(ctx, seam.OrphanInspectRequest{AttachmentCoordinate: attachment, OperationID: accepted.OperationID,
		ExpectedHeadID: cmd.ConversationHeadID, ExpectedGeneration: cmd.ExpectedConversationGeneration})
	if err != nil || !inspection.ReleaseAllowed {
		t.Fatalf("dead-owner inspection: %+v %v", inspection, err)
	}
	release, err := conversationStore.ReleaseOrphan(ctx, seam.OrphanReleaseCommand{OrphanInspectRequest: seam.OrphanInspectRequest{AttachmentCoordinate: attachment,
		OperationID: accepted.OperationID, ExpectedHeadID: cmd.ConversationHeadID, ExpectedGeneration: cmd.ExpectedConversationGeneration}, CommandID: "orphan-release", ObservationID: inspection.ObservationID, AcknowledgeUncertainty: true})
	if err != nil || release.Outcome != "released_uncertain" || release.RemoteOutcome != "unknown" {
		t.Fatalf("orphan release: %+v %v", release, err)
	}

	late := attribution
	late.AttemptID = "orphan-late-attempt"
	if err = usageStore.BeginAttempt(ctx, late); !isOrphanConflict(err) {
		t.Fatalf("late usage admission error=%v, want orphan conflict", err)
	}
	if err = usageStore.MarkEffect(ctx, attribution.AttemptID, seam.UsageEffect{ObservedAt: stamp.Add(2 * time.Second)}); !isOrphanConflict(err) {
		t.Fatalf("late usage effect error=%v, want orphan conflict", err)
	}
	if err = usageStore.FinishAttempt(ctx, attribution.AttemptID, seam.UsageAttemptResult{Outcome: "failed", FinishedAt: stamp.Add(3 * time.Second)}); !isOrphanConflict(err) {
		t.Fatalf("late usage finish error=%v, want orphan conflict", err)
	}
	after, err := usageStore.PolicySummary(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if after.PossibleEffect != before.PossibleEffect || after.Occupied != before.Occupied {
		t.Fatalf("orphan release refunded possible effect: before=%+v after=%+v", before, after)
	}
}

func isOrphanConflict(err error) bool {
	var typed seam.TypedError
	return err != nil && errors.As(err, &typed) && typed.Code == seam.CodeConversationActionConflict
}
