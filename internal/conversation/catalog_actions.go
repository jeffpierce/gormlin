package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogMutation applies one conversation action.
type catalogMutation func(context.Context, *seam.ConversationMutation) error

// catalogAction runs one conversation action. Actions are serialized so the
// route/attachment/presentation reads inside apply see no interleaved writer.
func (s *Store) catalogAction(ctx context.Context, action string, owner seam.CatalogActionOwner, request any, apply catalogMutation) (result seam.ConversationMutation, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	defer func() {
		if err == nil || errors.Is(err, errAgentConfigChangedDuringCreate) {
			return
		}
		code := seam.CodeProtocolUnqualified
		var typed seam.TypedError
		if errors.As(err, &typed) {
			code = typed.Code
		}
		attrs := []any{"module", "conversation", "action", action, "command_id", owner.CommandID,
			"endpoint_id", owner.Endpoint.EndpointID, "code", code, "cause", typed.UnderlyingCause.Type}
		// A missing, busy or stale conversation is the answer to the request; a
		// malformed request or an untyped failure is a fault worth a warning.
		if code == seam.CodeProtocolUnqualified {
			s.log.Warn("conversation: action refused", attrs...)
		} else {
			s.log.Info("conversation: action refused", append(attrs, "receipt", true)...)
		}
	}()
	hub.action.Lock()
	defer hub.action.Unlock()
	result = seam.ConversationMutation{CommandID: owner.CommandID, OperationID: seam.NewOpaqueID(),
		TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Action: action, CreatedAt: time.Now().UTC()}
	result.StandingRoute, _, err = ensureRoute(ctx)
	if err != nil {
		return result, err
	}
	if err = apply(ctx, &result); err != nil {
		return result, err
	}
	if result.StandingRoute, err = readStandingRoute(ctx); err != nil {
		return result, err
	}
	result.CatalogRevision = hub.catalogRevision()
	s.log.Info("conversation: action committed", "module", "conversation",
		"action", action, "operation_id", result.OperationID, "trace_id", result.TraceID,
		"command_id", result.CommandID, "endpoint_id", owner.Endpoint.EndpointID,
		"conversation_id", result.Conversation.ConversationID, "head_id", result.Conversation.HeadID,
		"generation", result.Conversation.Generation, "standing_route_id", result.StandingRoute.RouteID,
		"route_revision", result.StandingRoute.Revision, "catalog_revision", result.CatalogRevision,
		"presentation_revision", result.PresentationRevision, "replaced_pin_count", len(result.PresentationUpdates))
	return result, nil
}

// selectRoute retargets the standing route.
func selectRoute(_ context.Context, r seam.StandingRoute, target seam.OpaqueID) error {
	_, _, err := hub.setRoute(r.RouteKey, target)
	return err
}
