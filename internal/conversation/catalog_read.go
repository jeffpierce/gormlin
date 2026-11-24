package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogError builds a typed catalog refusal.
func catalogError(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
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
	return projectCoordinate(id, headID, generation, standingAgentID, err)
}

func projectCoordinate(id seam.OpaqueID, headID string, generation int64, standingAgentID string, err error) (seam.ConversationCoordinate, error) {
	var c seam.ConversationCoordinate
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
	files := func() (*TranscriptFiles, error) {
		f, _, ferr := transcriptFilesForAuthority(ctx, hub.boundHomes())
		return f, ferr
	}
	return fromArchive(c, err, files, func(view *TranscriptFiles) (seam.ConversationCoordinate, error) {
		headID, generation, standingAgentID, lerr := loadCoordinateFrom(ctx, view, string(id))
		if lerr != nil {
			return seam.ConversationCoordinate{}, lerr
		}
		return seam.ConversationCoordinate{ConversationID: id, StandingAgentID: seam.OpaqueID(standingAgentID),
			HeadID: seam.OpaqueID(headID), Generation: int(generation)}, nil
	})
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
func bumpCatalogRevision(ctx context.Context) error {
	hub.bumpCatalog(ctx)
	return nil
}

var _ seam.ConversationCatalogStore = (*Store)(nil)
