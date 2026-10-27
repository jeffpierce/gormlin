package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogReader is the read handle other conversation files still pass around
// (wave C removes it). The catalog reads below ignore it: their state is the
// in-process hub and the conversation transcripts.
type catalogReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func catalogError(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

// coordinateTx reads a conversation's owner and current head from its transcript.
func coordinateTx(ctx context.Context, _ catalogReader, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	var c seam.ConversationCoordinate
	l := hub.boundLedger()
	if l == nil {
		return c, errors.New("conversation: catalog is not bound to a data root")
	}
	t, err := LoadTranscript(ctx, l, string(id))
	var missing *NotFoundError
	if errors.As(err, &missing) {
		return c, catalogError(seam.CodeConversationMissing, "conversation_missing", "The exact conversation has no saved head.")
	}
	if err != nil {
		return c, err
	}
	return seam.ConversationCoordinate{ConversationID: id, StandingAgentID: seam.OpaqueID(t.StandingAgentID),
		HeadID: seam.OpaqueID(t.HeadID), Generation: int(t.Generation)}, nil
}

func standingRouteOf(ctx context.Context, q catalogReader, key string) (seam.StandingRoute, error) {
	var r seam.StandingRoute
	hr, err := hub.route(key)
	if err != nil {
		return r, err
	}
	r = seam.StandingRoute{RouteID: hr.id, RouteKey: string(hr.key), Revision: hr.revision}
	r.Target, err = coordinateTx(ctx, q, hr.conversation)
	if err == nil && r.Target.StandingAgentID != hr.agent {
		err = fmt.Errorf("conversation: route %s target owner mismatch", r.RouteID)
	}
	return r, err
}

// routeTx reads the prime standing route; sql.ErrNoRows means none was set.
func routeTx(ctx context.Context, q catalogReader) (seam.StandingRoute, error) {
	return standingRouteOf(ctx, q, StandingAgentID)
}

func catalogRevisionTx(context.Context, catalogReader) (int64, error) {
	return hub.catalogRevision(), nil
}

// agentMainTx reports whether conversationID is the addressed agent's route target.
func agentMainTx(_ context.Context, _ catalogReader, agentID, conversationID seam.OpaqueID) (bool, error) {
	hr, err := hub.route(string(agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && hr.conversation == conversationID, err
}

// bumpCatalogRevisionTx advances the in-process catalog revision.
func bumpCatalogRevisionTx(_ context.Context, _ *ledger.WriteTx) error {
	hub.bumpCatalog()
	return nil
}

var _ seam.ConversationCatalogStore = (*Store)(nil)
