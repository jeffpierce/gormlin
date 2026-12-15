package conversation

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// While a goal holds a child conversation's automatic work, the start claims
// only the person's own input (here their dag_hold answer): the claim checks the batch against the pending
// items in that scope, and the woken items (an agent message, review feedback)
// stay pending and unclaimed. An unscoped claim of the same batch is still a
// changed batch.
func TestScopedInboxStartClaimsOnlyThePersonsInput(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	admit := func(kind string, origin seam.InboxOrigin, source string) seam.OpaqueID {
		identity := seam.WorkProducerIdentity{Kind: kind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
		producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		cmd := seam.WakeCreateCommand{InboxOrigin: origin, InboxSourceRef: source, CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
			Source: target, Destination: target, ExpectedConfigRevision: 1, Input: seam.TextContent("input from " + string(origin)),
			Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
		wake, err := s.AdmitWake(ctx, producer, cmd)
		if err != nil {
			t.Fatal(err)
		}
		return wake.WorkOriginID
	}
	agent := admit(GoalCommandWorkProducerKind, seam.InboxOriginAgent, "")
	feedback := admit("review.feedback", seam.InboxOriginOperator, seam.InboxSourceReviewFeedback)
	typed := admit(GoalCommandWorkProducerKind, seam.InboxOriginDAGHold, "")
	all, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(all) != 3 {
		t.Fatalf("pending %+v err %v, want 3 items", all, err)
	}
	mine := seam.InboxScopeDirectOperator.InScope(all)
	if len(mine) != 1 || mine[0].ItemID != typed {
		t.Fatalf("direct operator scope kept %+v, want only %s", mine, typed)
	}

	unscoped := claimCommand(target, mine)
	var typedErr seam.TypedError
	if err := s.claimInboxStart(ctx, unscoped, seam.NewOpaqueID()); !errors.As(err, &typedErr) || typedErr.UnderlyingCause.Type != "inbox_batch_changed" {
		t.Fatalf("unscoped claim of a partial batch: %v, want inbox_batch_changed", err)
	}
	scoped := claimCommand(target, mine)
	scoped.InboxScope = seam.InboxScopeDirectOperator
	if err := s.claimInboxStart(ctx, scoped, seam.NewOpaqueID()); err != nil {
		t.Fatalf("scoped claim of the person's input: %v", err)
	}
	left, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []seam.OpaqueID
	for _, item := range left {
		ids = append(ids, item.ItemID)
	}
	if len(ids) != 2 || !slices.Contains(ids, agent) || !slices.Contains(ids, feedback) {
		t.Fatalf("after the scoped claim pending %v, want the agent message %s and review feedback %s", ids, agent, feedback)
	}
}
