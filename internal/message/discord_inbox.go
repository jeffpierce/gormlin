package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SubmitDiscordInbox routes verified transport input into the same durable
// inbox pump used by the operator UI. The endpoint and actor arrive only from
// trusted host composition, never from Discord payload or page JSON.
func (a *Authority) SubmitDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission) (seam.DiscordInboxReceipt, error) {
	store, ok := a.store.(seam.DiscordInboxStore)
	if !ok {
		return seam.DiscordInboxReceipt{}, errors.New("conversation inbox is unavailable")
	}
	if hasProviderParts(admission.Content, 0) {
		return seam.DiscordInboxReceipt{}, errors.New("provider continuation state is not operator input")
	}
	receipt, err := store.SubmitDiscordInbox(ctx, admission)
	if err != nil {
		return receipt, err
	}
	owner := seam.AttachmentCoordinate{Endpoint: admission.Endpoint, AttachmentID: receipt.Attachment.AttachmentID,
		AttachmentRevision: receipt.Attachment.Revision, ConversationID: receipt.Conversation.ConversationID}
	a.rememberInboxOwner(owner)
	a.scheduleInbox(receipt.Conversation.ConversationID)
	return receipt, nil
}
