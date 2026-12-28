package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeCatalogCandidate struct {
	conversation  seam.ConversationCoordinate
	attachment    seam.ConversationAttachment
	sourceReceipt seam.OpaqueID
	sourceSession string
}

func (s *Store) InspectNativeCatalog(ctx context.Context, query seam.NativeCatalogQuery, snapshot seam.NativeCatalogSnapshot) (offer seam.NativeCatalogOffer, err error) {
	offer.Conversation = seam.ConversationCoordinate{ConversationID: query.ConversationID}
	offer.Snapshot, offer.ProviderEffect = snapshot, false
	offer.Conversation, err = readCoordinate(ctx, query.ConversationID)
	if err != nil {
		return offer, err
	}
	candidate, qualifyErr := qualifyNativeCatalog(ctx, query, snapshot)
	if qualifyErr == nil {
		offer.Available, offer.Reason = true, "Ready to prepare a native tool refresh."
		offer.SourceReceiptID, offer.SourceSessionID = candidate.sourceReceipt, candidate.sourceSession
	} else {
		var typed seam.TypedError
		if errors.As(qualifyErr, &typed) {
			offer.Reason = typed.Message
		} else {
			return offer, qualifyErr
		}
	}
	offer.Refresh, err = latestNativeCatalogRefresh(ctx, query.ConversationID)
	if err != nil {
		return offer, err
	}
	return offer, nil
}
func (s *Store) LoadNativeCatalogRefresh(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, snapshot seam.NativeCatalogSnapshot) (*seam.NativeCatalogRefreshRef, error) {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return nil, nil
	}
	stored, err := loadNativeCatalogRefreshByConversation(ctx, cmd.ConversationID)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	query := nativeCatalogQueryForCommand(cmd, snapshot)
	candidate, err := qualifyNativeCatalog(ctx, query, snapshot)
	if err != nil {
		return nil, err
	}
	// The refresh is of the conversation, model and tools this send runs with,
	// whatever changed since the person asked for it.
	ref := stored.ref
	ref.SourceReceiptID, ref.SourceSessionID = candidate.sourceReceipt, candidate.sourceSession
	ref.HeadID, ref.Generation, ref.Snapshot = query.ExpectedHeadID, query.ExpectedGeneration, snapshot
	return &ref, nil
}
func nativeCatalogQueryForCommand(cmd seam.SendCommand, snapshot seam.NativeCatalogSnapshot) seam.NativeCatalogQuery {
	return seam.NativeCatalogQuery{AttachmentCoordinate: cmd.Origin.AttachmentCoordinate, ExpectedHeadID: cmd.ConversationHeadID, ExpectedGeneration: cmd.ExpectedConversationGeneration, ModelBindingID: snapshot.Binding.ModelBindingID, RouteModel: snapshot.RouteModel.RouteModelIntent}
}

func latestNativeCatalogRefresh(_ context.Context, conversationID seam.OpaqueID) (*seam.NativeCatalogRefreshState, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for i := len(live.refreshes) - 1; i >= 0; i-- {
		r := live.refreshes[i]
		if r.conversationID != conversationID {
			continue
		}
		state := seam.NativeCatalogRefreshState{NativeCatalogRefreshRef: r.ref, State: seam.NativeCatalogRefreshStatus(r.state), OperationID: r.operationID}
		return &state, nil
	}
	return nil, nil
}

func nativeCatalogUnavailable(reason, message string) error {
	return seam.TypedError{Code: seam.CodeNativeCatalogUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func nativeCatalogStale(reason, message string) error {
	return seam.TypedError{Code: seam.CodeNativeCatalogStale, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}
