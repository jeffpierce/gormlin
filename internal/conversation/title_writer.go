package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.PendingConversationTitleWriter = (*Store)(nil)

// DerivePendingConversationTitle applies a title input captured after normal
// admission (for example, a selected goal objective). It deliberately does
// not compare the captured head or generation: those are not title identity.
func (s *Store) DerivePendingConversationTitle(ctx context.Context, principal seam.OpaqueID, expected seam.ConversationCoordinate, input seam.Content) (bool, error) {
	owner, err := conversationPrincipalID(ctx)
	if err != nil {
		return false, err
	}
	if principal == "" || owner != principal {
		return false, catalogError(seam.CodeAttachmentStale, "principal_mismatch", "The title update principal does not own this conversation.")
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return false, err
	}
	var root ConversationRoot
	if found, err := files.ReadFact(ctx, string(expected.ConversationID), factRoot, &root); err != nil {
		return false, err
	} else if !found {
		return false, &NotFoundError{ConversationID: string(expected.ConversationID)}
	}
	if root.StandingAgentID != string(expected.StandingAgentID) {
		return false, catalogError(seam.CodeProtocolUnqualified, "conversation_owner_mismatch", "The title update conversation identity does not match.")
	}
	return setPendingInputTitleTx(ctx, nil, expected.ConversationID, input)
}
