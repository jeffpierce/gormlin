package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func logSendAcceptance(log *slog.Logger, cmd seam.SendCommand, accepted seam.Accepted, cause string) {
	decision := "refused"
	if accepted.State == seam.AcceptanceAccepted {
		decision = "accepted"
	}
	if cause == "" && accepted.Error != nil {
		cause = string(accepted.Error.Code)
	}
	log.Info("message.send.acceptance", "receipt", true, "conversation_id", cmd.ConversationID,
		"decision", decision, "cause", cause)
}
