package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReserveMessageCommand is the host-only early GUI reservation. Message calls
// it before route selection and carries the opaque owner into BeginDispatch.
func (s *Store) ReserveMessageCommand(ctx context.Context, command seam.SendCommand) (context.Context, seam.MessageCommandReservation, error) {
	if command.Origin == nil || command.Origin.Kind != "local-gui" {
		return ctx, nil, journalError(seam.CodeAttachmentStale, "missing_origin", "A live conversation attachment is required.")
	}
	claim, err := reserveOwnedCommand(commandOwnerDispatch, command.CommandID, guiCommandReservationIdentity(command))
	if err != nil {
		return ctx, nil, err
	}
	if claim.existing {
		claim.finish(true)
		return ctx, nil, journalError(seam.CodeConversationActionConflict, "command_already_admitted", "This command was already admitted; inspect its existing operation instead of resending.")
	}
	return withCommandClaim(ctx, claim), claim, nil
}
