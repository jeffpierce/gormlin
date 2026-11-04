package teams

import (
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func responseText(content *seam.Content) string {
	if content == nil {
		return ""
	}
	var parts []string
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText && strings.TrimSpace(block.Text) != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// postReply writes a woken member's completed reply into its team channel as
// that agent's post. It wakes nobody: only an explicit teams-tool post does.
// One delivery posts at most once, here and after a restart.
func (s *Store) postReply(item PendingDelivery, response *seam.Content) error {
	if item.Message.Channel != ChannelTeam {
		return nil
	}
	text := responseText(response)
	if text == "" {
		s.log.Debug("teams.reply_without_text", "message_id", item.Message.MessageID, "delivery_id", item.Delivery.DeliveryID, "agent_id", item.Delivery.TargetAgentID)
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	if s.replied[item.Delivery.DeliveryID] {
		return nil
	}
	d := s.destLocked(destKey{kind: ChannelTeam, channel: item.Message.ChannelID})
	line := transcriptLine{Kind: lineMessage, MessageID: string(seam.NewOpaqueID()), CommandID: replyCommandPrefix + item.Delivery.DeliveryID,
		SenderID: item.Delivery.TargetAgentID, OwnerID: item.Message.OwnerID, Channel: ChannelTeam, ChannelID: item.Message.ChannelID,
		ChannelRevision: item.Message.ChannelRevision, Body: text, At: time.Now().UTC()}
	if err := s.appendLocked(d, line); err != nil {
		return err
	}
	s.log.Info("teams.reply_posted", "message_id", line.MessageID, "to_message_id", item.Message.MessageID, "delivery_id", item.Delivery.DeliveryID,
		"agent_id", item.Delivery.TargetAgentID, "channel_id", item.Message.ChannelID, "bytes", len(text))
	return nil
}

// appendNotice writes a Teams line into a channel that wakes nobody.
func (s *Store) appendNotice(owner string, channel NamedChannel, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	d := s.destLocked(destKey{kind: ChannelTeam, channel: channel.ChannelID})
	line := transcriptLine{Kind: lineMessage, MessageID: string(seam.NewOpaqueID()), SenderID: NoticeSender, OwnerID: owner,
		Channel: ChannelTeam, ChannelID: channel.ChannelID, ChannelRevision: channel.Revision, Body: text, At: time.Now().UTC()}
	if err := s.appendLocked(d, line); err != nil {
		return fmt.Errorf("teams: write channel notice: %w", err)
	}
	s.log.Info("teams.notice_posted", "message_id", line.MessageID, "channel_id", channel.ChannelID)
	return nil
}

// noteError remembers a reconcile failure for diagnostics and the log.
func (s *Store) noteError(what, deliveryID string, err error) {
	s.mu.Lock()
	s.lastError = fmt.Sprintf("%s for delivery %s: %v", what, deliveryID, err)
	s.mu.Unlock()
	s.log.Warn("teams.reconcile_failed", "step", what, "delivery_id", deliveryID, "cause", err.Error(), "effect", "delivery stays unsettled; retried")
}
