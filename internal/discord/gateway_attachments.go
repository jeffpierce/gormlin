package discord

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/bwmarrin/discordgo"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxInboundBlocks = 33
	maxInboundBytes  = 32 << 20
)

// attachmentBlock turns one Discord attachment into a content block: the
// imported artifact when the import passes, otherwise a visible "unavailable"
// outcome whose cause names the bound hit or the import error. imported counts
// the bytes already imported for this message.
func (g *Gateway) attachmentBlock(ctx context.Context, messageID string, attachment *discordgo.MessageAttachment,
	blockCount int, imported *int64) seam.ContentBlock {
	remote := RemoteAttachment{ID: attachment.ID, URL: attachment.URL, Filename: attachment.Filename,
		ContentType: attachment.ContentType, Size: int64(attachment.Size)}
	cause := ""
	switch {
	case g.config.ImportAttachment == nil:
		cause = "no attachment import is configured"
	case blockCount >= maxInboundBlocks:
		cause = "the message already has the maximum number of content blocks"
	case *imported+remote.Size > maxInboundBytes:
		cause = "the message's attachments exceed the total import size bound"
	default:
		block, err := g.config.ImportAttachment(ctx, remote)
		if err == nil {
			*imported += remote.Size
			slog.Debug("discord attachment imported", "module", "discord", "message_id", messageID,
				"attachment_id", attachment.ID, "size", remote.Size)
			return block
		}
		cause = err.Error()
	}
	slog.Warn("discord attachment not imported", "module", "discord", "effect", "the message carries an unavailable-attachment marker instead of the file", "message_id", messageID,
		"attachment_id", attachment.ID, "size", remote.Size, "cause", cause)
	data, _ := json.Marshal(AttachmentOutcome{AttachmentID: attachment.ID, Filename: attachment.Filename,
		Status: "unavailable", Cause: "attachment was not imported: " + cause})
	return seam.ContentBlock{Type: seam.ContentBlockResource, Data: data, Filename: attachment.Filename, Size: int64(attachment.Size)}
}
