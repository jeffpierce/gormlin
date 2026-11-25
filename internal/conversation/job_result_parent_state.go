package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ParentArchivedCause is the cause type HoldsInboxSource gives a parent that
// is not in the active folder but is in the archive. The code stays
// ERR-CONVERSATION-MISSING; the job outbox (internal/jobs) keeps such a result
// for the chat's return, and settles once as undeliverable a parent that is in
// neither folder (deleted: it never comes back).
const ParentArchivedCause = "conversation_archived"

// parentMissingCause tells an archived parent from a deleted one when the
// active-folder read says the conversation is missing. Any other error, and a
// conversation in neither folder, is returned as it was. An archive that could
// not be read returns that error, so the caller retries instead of deciding the
// chat is gone.
func parentMissingCause(ctx context.Context, parent seam.OpaqueID, err error) error {
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConversationMissing {
		return err
	}
	if _, archivedErr := readHistoricalCoordinate(ctx, parent); archivedErr != nil {
		if isConversationMissing(archivedErr) {
			return err
		}
		return archivedErr
	}
	return catalogError(seam.CodeConversationMissing, ParentArchivedCause, "The conversation is archived.")
}
