package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogError builds a typed catalog refusal.
func catalogError(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

// readCoordinate reads a conversation's owner and current head from its transcript.
func readCoordinate(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	var c seam.ConversationCoordinate
	l := hub.boundHomes()
	if l == nil {
		return c, errors.New("conversation: catalog is not bound to a data root")
	}
	headID, generation, standingAgentID, err := loadCoordinate(ctx, l, string(id))
	var missing *NotFoundError
	if errors.As(err, &missing) {
		return c, catalogError(seam.CodeConversationMissing, "conversation_missing", "The exact conversation has no saved head.")
	}
	if err != nil {
		return c, err
	}
	return seam.ConversationCoordinate{ConversationID: id, StandingAgentID: seam.OpaqueID(standingAgentID),
		HeadID: seam.OpaqueID(headID), Generation: int(generation)}, nil
}

// readHistoricalCoordinate is readCoordinate for a conversation that may have been archived: an archived
// conversation still exists (its transcript is in transcripts/archive/) and keeps the identity that Jobs
// runs and other retained records name. A conversation in neither folder is still missing.
func readHistoricalCoordinate(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	c, err := readCoordinate(ctx, id)
	var typed seam.TypedError
	if err == nil || !errors.As(err, &typed) || typed.Code != seam.CodeConversationMissing {
		return c, err
	}
	l := hub.boundHomes()
	files, _, ferr := transcriptFilesForAuthority(ctx, l)
	if ferr != nil {
		return c, err
	}
	view, verr := files.archiveView()
	if verr != nil {
		return c, err
	}
	headID, generation, standingAgentID, lerr := loadCoordinateFrom(ctx, view, string(id))
	var missing *NotFoundError
	if errors.As(lerr, &missing) {
		return c, err
	}
	if lerr != nil {
		return c, lerr
	}
	return seam.ConversationCoordinate{ConversationID: id, StandingAgentID: seam.OpaqueID(standingAgentID),
		HeadID: seam.OpaqueID(headID), Generation: int(generation)}, nil
}

func standingRouteOf(ctx context.Context, key string) (seam.StandingRoute, error) {
	var r seam.StandingRoute
	hr, err := hub.route(key)
	if err != nil {
		return r, err
	}
	r = seam.StandingRoute{RouteID: hr.id, RouteKey: string(hr.key), Revision: hr.revision}
	r.Target, err = readCoordinate(ctx, hr.conversation)
	return r, err
}

// readStandingRoute reads the prime standing route; errNotFound means none was set.
func readStandingRoute(ctx context.Context) (seam.StandingRoute, error) {
	return standingRouteOf(ctx, StandingAgentID)
}

// agentMain reports whether conversationID is the addressed agent's route target.
func agentMain(_ context.Context, agentID, conversationID seam.OpaqueID) (bool, error) {
	hr, err := hub.route(string(agentID))
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	return err == nil && hr.conversation == conversationID, err
}

// bumpCatalogRevision advances the in-process catalog revision.
func bumpCatalogRevision(_ context.Context) error {
	hub.bumpCatalog()
	return nil
}

var _ seam.ConversationCatalogStore = (*Store)(nil)
