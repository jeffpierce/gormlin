package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogMutation applies one conversation action. The tx is always nil: the
// catalog has no transaction any more, wave C drops the parameter.
type catalogMutation func(context.Context, *ledger.WriteTx, *seam.ConversationMutation) error

// actionDigest hashes an action's intent. Other conversation files still key
// their own command records on it; the catalog itself no longer does.
func actionDigest(action string, owner seam.CatalogActionOwner, request any) (string, error) {
	// Creation targets an explicit route or agent. Catalog/config revisions are
	// observations made by the UI, not part of that command's intent.
	switch command := request.(type) {
	case seam.NewConversationCommand:
		if action == "new" {
			command.ExpectedRouteRevision = 0
			request = command
		}
	case seam.NewAgentConversationCommand:
		if action == "agent-new" {
			command.ExpectedConfigRevision = 0
			command.ExpectedDefinitionRevision = 0
			request = command
		}
	case seam.RenameConversationCommand:
		if action == "rename" {
			command.ExpectedMetadataRevision = 0
			request = command
		}
	case seam.PromoteConversationCommand:
		if action == "promote" {
			command.ExpectedRouteRevision = 0
			command.ExpectedHeadID = ""
			command.ExpectedConversationGeneration = 0
			request = command
		}
	}
	return legacyActionDigest(action, owner, request)
}

func legacyActionDigest(action string, owner seam.CatalogActionOwner, request any) (string, error) {
	body, err := json.Marshal(struct {
		Action   string
		Endpoint seam.SurfaceEndpoint
		Request  any
	}{action, owner.Endpoint, request})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// readCatalogReplay is retained for callers; there are no stored receipts to
// replay, so an action always runs.
func (s *Store) readCatalogReplay(_ context.Context, _ string, _ seam.CatalogActionOwner, _ any) (seam.ConversationMutation, bool, error) {
	return seam.ConversationMutation{}, false, nil
}

// catalogAction runs one conversation action. Actions are serialized so the
// route/attachment/presentation reads inside apply see no interleaved writer.
func (s *Store) catalogAction(ctx context.Context, action string, owner seam.CatalogActionOwner, request any, apply catalogMutation) (result seam.ConversationMutation, err error) {
	defer func() {
		if err == nil || errors.Is(err, errAgentConfigChangedDuringCreate) {
			return
		}
		code := seam.CodeProtocolUnqualified
		var typed seam.TypedError
		if errors.As(err, &typed) {
			code = typed.Code
		}
		s.log.Warn("conversation: action refused", "module", "conversation", "action", action,
			"command_id", owner.CommandID, "endpoint_id", owner.Endpoint.EndpointID,
			"endpoint_generation", owner.Endpoint.Generation, "code", code, "cause", typed.UnderlyingCause.Type)
	}()
	hub.action.Lock()
	defer hub.action.Unlock()
	if err = requireEndpointTx(ctx, nil, owner.Endpoint); err != nil {
		return result, err
	}
	result = seam.ConversationMutation{CommandID: owner.CommandID, OperationID: seam.NewOpaqueID(),
		TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Action: action, CreatedAt: time.Now().UTC()}
	result.StandingRoute, _, err = ensureRouteTx(ctx, nil)
	if err != nil {
		return result, err
	}
	if err = apply(ctx, nil, &result); err != nil {
		return result, err
	}
	if result.StandingRoute, err = routeTx(ctx, nil); err != nil {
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

func checkRoute(r seam.StandingRoute, id seam.OpaqueID, revision int64) error {
	if r.RouteID != id || r.Revision != revision {
		return catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing route has changed; refresh it before this action.")
	}
	return nil
}

func checkRouteIdentity(r seam.StandingRoute, id seam.OpaqueID) error {
	if r.RouteID != id {
		return catalogError(seam.CodeStandingRouteStale, "route_identity_changed", "The standing route identity changed; select its current route.")
	}
	return nil
}

// selectRouteTx retargets the standing route the action observed. A route that
// changed since the action read it is refused.
func selectRouteTx(_ context.Context, _ *ledger.WriteTx, r seam.StandingRoute, target seam.OpaqueID) error {
	current, err := hub.route(r.RouteKey)
	if err != nil {
		return err
	}
	if current.revision != r.Revision {
		return catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing route changed before this action could commit.")
	}
	_, _, err = hub.setRoute(r.RouteKey, target)
	return err
}
