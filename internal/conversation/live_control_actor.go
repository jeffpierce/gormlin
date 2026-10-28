package conversation

import (
	"context"
	"database/sql"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateLiveControlActorTx is the current actor authorization witness. It
// deliberately does not qualify the target: a principal may control a
// different accepted operation than the one which supplied the actor proof.
func validateLiveControlActorTx(ctx context.Context, actor seam.LiveControlActor) error {
	if err := validateLiveControlActor(actor); err != nil {
		return err
	}
	return validateLiveControlActorReadTx(ctx, actor)
}

func validateLiveControlActorReadTx(ctx context.Context, actor seam.LiveControlActor) error {
	if err := validateLiveControlActor(actor); err != nil {
		return err
	}
	if actor.Endpoint != nil {
		return requireEndpointTx(ctx, *actor.Endpoint)
	}
	accepted, origin, err := readAcceptedDispatch(ctx, actor.OperationID)
	if err != nil {
		return err
	}
	actorOrigin := actor.Origin
	actorOrigin.Endpoint = origin.Endpoint
	durablePrincipal := origin.Endpoint.PrincipalID
	if durablePrincipal == "" && origin.Work != nil {
		durablePrincipal = origin.Work.Producer.PrincipalID
	}
	if accepted.OperationID != actor.OperationID || accepted.StandingAgentID != actor.StandingAgentID ||
		accepted.ConfigRevision.String() != actor.ConfigRevision.String() || !reflect.DeepEqual(origin, actorOrigin) {
		return admissionConflict("live_control_actor_provenance", "The AI live-control actor is not the accepted operation provenance.")
	}
	if durablePrincipal == "" || actor.PrincipalID != durablePrincipal {
		return admissionConflict("live_control_actor_principal", "The AI live-control actor principal is not the accepted durable principal.")
	}
	return requireToolStarted(ctx, actor.OperationID, actor.ToolCallID)
}

type catalogRowsReader interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

// readAcceptedDispatch returns the acceptance this process recorded for an
// operation in the dispatch-intent book (journal_book.go).
func readAcceptedDispatch(_ context.Context, operationID seam.OpaqueID) (seam.Accepted, seam.AcceptedOrigin, error) {
	intent, ok := dispatchIntentFor(string(operationID))
	if !ok || intent.Accepted.OperationID != operationID {
		return seam.Accepted{}, seam.AcceptedOrigin{}, admissionProtocol("live_control_operation_missing", "The accepted live-control operation is unavailable.")
	}
	accepted, origin := intent.Accepted, intent.Origin
	if accepted.SchemaVersion != seam.SchemaAccepted || accepted.State != seam.AcceptanceAccepted ||
		accepted.ReceiptID == "" || accepted.MessageID == "" || origin.ConversationID != accepted.ConversationID {
		return accepted, origin, admissionProtocol("live_control_acceptance", "The recorded live-control acceptance is inconsistent.")
	}
	if origin.Kind != "local-gui" && origin.Kind != "work" {
		return accepted, origin, admissionProtocol("live_control_origin", "The live-control origin kind is unsupported.")
	}
	if origin.Kind == "local-gui" && (origin.Endpoint.EndpointID == "" || origin.Endpoint.Generation <= 0 || origin.Endpoint.PrincipalID == "") {
		return accepted, origin, admissionProtocol("live_control_origin", "The GUI origin endpoint is invalid.")
	}
	if origin.Kind == "work" && (origin.Work == nil || origin.Work.WorkOriginID == "" || origin.Work.OriginOperationID == "" ||
		origin.Work.InvocationID == "" || origin.Work.Producer.Kind == "" || origin.Work.Producer.ResourceID == "" ||
		origin.Work.Producer.PrincipalID == "" || origin.Work.Producer.StandingAgentID == "" || origin.Work.Producer.ConversationID == "") {
		return accepted, origin, admissionProtocol("live_control_origin", "The work origin is incomplete.")
	}
	return accepted, origin, nil
}

func requireToolStarted(_ context.Context, operationID seam.OpaqueID, toolCallID string) error {
	factsMu.Lock()
	defer factsMu.Unlock()
	if f := opFacts[operationID]; f != nil && f.tools[toolCallID] {
		return nil
	}
	return admissionConflict("live_control_tool_missing", "The AI live-control tool call has no recorded tool.started.")
}
