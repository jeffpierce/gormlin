package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SubmitDiscordInbox admits one host-verified Discord event into the normal
// operator inbox. Source identity lookup precedes Main resolution so a
// redelivery remains bound to its original conversation after tab changes.
func (s *Store) SubmitDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	if err := validateDiscordAdmission(admission); err != nil {
		return out, err
	}
	payloadDigest, routeDigest, err := discordDigests(admission.Content, admission.Source.RouteIntent)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, admission.Endpoint); err != nil {
		return out, err
	}
	var oldPrincipal, oldBot, oldOperator, oldChannel, oldPayload, oldRoute, itemID, conversationID string
	err = tx.QueryRow(ctx, `SELECT principal_id,bot_id,operator_id,dm_channel_id,payload_digest,route_digest,item_id,conversation_id
		FROM discord_source_events WHERE integration_id=? AND event_id=?`, string(admission.Source.IntegrationID), admission.Source.EventID).
		Scan(&oldPrincipal, &oldBot, &oldOperator, &oldChannel, &oldPayload, &oldRoute, &itemID, &conversationID)
	if err == nil {
		if oldPrincipal != string(admission.Endpoint.PrincipalID) || oldBot != admission.Source.BotID ||
			oldOperator != admission.Source.OperatorID || oldChannel != admission.Source.DMChannelID ||
			oldPayload != payloadDigest || oldRoute != routeDigest {
			return out, catalogError(seam.CodeConversationActionConflict, "discord_event_reused", "This Discord event identity was already used with different content or routing.")
		}
		return readDiscordDuplicate(ctx, tx, admission.Endpoint, itemID, conversationID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	target, err := discordTargetTx(ctx, tx, admission)
	if err != nil {
		return out, err
	}
	attachment, err := openAttachmentTx(ctx, tx, admission.Endpoint, target.ConversationID)
	if err != nil {
		return out, err
	}
	if admission.Source.RouteIntent != nil && admission.Source.RouteIntent.RemoteThreadID != "" {
		if err = bindDiscordThreadTx(ctx, tx, admission.Source, target, attachment); err != nil {
			return out, err
		}
	}
	coord := seam.AttachmentCoordinate{Endpoint: admission.Endpoint, AttachmentID: attachment.AttachmentID,
		AttachmentRevision: attachment.Revision, ConversationID: target.ConversationID}
	sequence, err := nextInboxSequenceTx(ctx, tx)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	itemIDValue := seam.NewOpaqueID()
	command := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
		CommandID: itemIDValue, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: int(target.Generation),
		MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Input: admission.Content, Stream: true, Origin: &seam.AcceptedOrigin{AttachmentCoordinate: coord, Kind: "local-gui", Transport: "discord"}}
	contentJSON, err := json.Marshal(admission.Content)
	if err != nil {
		return out, err
	}
	sendJSON, err := json.Marshal(command)
	if err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_inbox(item_id,conversation_id,principal_id,origin,transport,source_ref,content_json,send_json,state,revision,created_at,arrival_sequence)
		VALUES(?,?,?,'operator','discord','Discord DM',?,?,'pending',1,?,?)`, string(itemIDValue), string(target.ConversationID),
		string(admission.Endpoint.PrincipalID), string(contentJSON), string(sendJSON), now.Format(time.RFC3339Nano), sequence)
	if err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO discord_source_events(integration_id,event_id,principal_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,payload_digest,route_digest,item_id,conversation_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(admission.Source.IntegrationID), admission.Source.EventID,
		string(admission.Endpoint.PrincipalID), admission.Source.BotID, admission.Source.OperatorID,
		admission.Source.DMChannelID, admission.Source.BindingRev, admission.Source.ConfigRev,
		payloadDigest, routeDigest, string(itemIDValue), string(target.ConversationID), now.Format(time.RFC3339Nano))
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	out = seam.DiscordInboxReceipt{Conversation: target, Attachment: attachment, Item: seam.InboxItem{
		ItemID: itemIDValue, ConversationID: target.ConversationID, Origin: "operator", Transport: "discord",
		SourceRef: "Discord DM", Content: admission.Content, State: "pending", Revision: 1,
		ArrivalSequence: sequence, CreatedAt: now, Send: &command}}
	return out, nil
}

func validateDiscordAdmission(a seam.DiscordInboxAdmission) error {
	s := a.Source
	if s.IntegrationID == "" || s.EventID == "" || s.BotID == "" || s.OperatorID == "" || s.DMChannelID == "" ||
		s.BindingRev < 1 || s.ConfigRev < 1 || len(s.EventID) > 128 || !inboxHasContent(a.Content) {
		return admissionProtocol("discord_event_invalid", "The Discord event is missing required host-verified identity or content.")
	}
	if len(a.Content.Blocks) > 64 {
		return admissionProtocol("discord_content_limit", "This Discord message has too many content blocks.")
	}
	return nil
}

func discordDigests(content seam.Content, intent *seam.DiscordRouteIntent) (string, string, error) {
	contentJSON, err := json.Marshal(content)
	if err != nil {
		return "", "", err
	}
	routeJSON, err := json.Marshal(intent)
	if err != nil {
		return "", "", err
	}
	return digestDiscord(contentJSON), digestDiscord(routeJSON), nil
}

func digestDiscord(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func discordTargetTx(ctx context.Context, tx *ledger.WriteTx, a seam.DiscordInboxAdmission) (seam.ConversationCoordinate, error) {
	intent := a.Source.RouteIntent
	if intent == nil || (intent.RemoteMessageID == "" && intent.RemoteThreadID == "") {
		main, err := routeTx(ctx, tx)
		return main.Target, err
	}
	if intent.RemoteThreadID != "" {
		var conversationID string
		err := tx.QueryRow(ctx, `SELECT conversation_id FROM discord_route_threads WHERE integration_id=? AND bot_id=? AND dm_channel_id=? AND remote_thread_id=?`,
			string(a.Source.IntegrationID), a.Source.BotID, a.Source.DMChannelID, intent.RemoteThreadID).Scan(&conversationID)
		if err == nil {
			if intent.RemoteMessageID != "" {
				var messageConversation string
				checkErr := tx.QueryRow(ctx, `SELECT conversation_id FROM discord_route_messages WHERE integration_id=? AND bot_id=? AND dm_channel_id=? AND remote_message_id=?`,
					string(a.Source.IntegrationID), a.Source.BotID, a.Source.DMChannelID, intent.RemoteMessageID).Scan(&messageConversation)
				if checkErr != nil || messageConversation != conversationID {
					return seam.ConversationCoordinate{}, admissionProtocol("discord_route_mismatch", "The Discord thread and reply do not map to the same saved conversation.")
				}
			}
			return coordinateTx(ctx, tx, seam.OpaqueID(conversationID))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return seam.ConversationCoordinate{}, err
		}
		if intent.RemoteMessageID == "" {
			return seam.ConversationCoordinate{}, admissionProtocol("discord_route_unknown", "The Discord thread is not mapped to a saved Gormlin conversation.")
		}
	}
	if intent.RemoteMessageID == "" {
		return seam.ConversationCoordinate{}, admissionProtocol("discord_route_unsupported", "This Discord reply does not identify a supported prior conversation message.")
	}
	var conversationID string
	err := tx.QueryRow(ctx, `SELECT conversation_id FROM discord_route_messages
		WHERE integration_id=? AND bot_id=? AND dm_channel_id=? AND remote_message_id=?`,
		string(a.Source.IntegrationID), a.Source.BotID, a.Source.DMChannelID, intent.RemoteMessageID).Scan(&conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.ConversationCoordinate{}, admissionProtocol("discord_route_unknown", "The referenced Discord message is not mapped to a saved Gormlin conversation.")
	}
	if err != nil {
		return seam.ConversationCoordinate{}, err
	}
	return coordinateTx(ctx, tx, seam.OpaqueID(conversationID))
}

func bindDiscordThreadTx(ctx context.Context, tx *ledger.WriteTx, source seam.DiscordSourceEvent,
	target seam.ConversationCoordinate, attachment seam.ConversationAttachment) error {
	_, err := tx.Exec(ctx, `INSERT OR IGNORE INTO discord_route_threads(integration_id,bot_id,dm_channel_id,remote_thread_id,conversation_id,attachment_id,created_at)
		VALUES(?,?,?,?,?,?,?)`, string(source.IntegrationID), source.BotID, source.DMChannelID, source.RouteIntent.RemoteThreadID,
		string(target.ConversationID), string(attachment.AttachmentID), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	var conversationID, attachmentID string
	err = tx.QueryRow(ctx, `SELECT conversation_id,attachment_id FROM discord_route_threads WHERE integration_id=? AND bot_id=? AND dm_channel_id=? AND remote_thread_id=?`,
		string(source.IntegrationID), source.BotID, source.DMChannelID, source.RouteIntent.RemoteThreadID).Scan(&conversationID, &attachmentID)
	if err != nil {
		return err
	}
	if conversationID != string(target.ConversationID) || attachmentID != string(attachment.AttachmentID) {
		return catalogError(seam.CodeConversationActionConflict, "discord_thread_reused", "This Discord thread identity is already mapped to another saved conversation.")
	}
	return nil
}

func readDiscordDuplicate(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, itemID, conversationID string) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	target, err := coordinateTx(ctx, tx, seam.OpaqueID(conversationID))
	if err != nil {
		return out, err
	}
	attachment, err := openAttachmentTx(ctx, tx, endpoint, target.ConversationID)
	if err != nil {
		return out, err
	}
	item, err := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=? AND principal_id=?",
		itemID, string(endpoint.PrincipalID)))
	if err != nil {
		return out, err
	}
	if item.ConversationID != target.ConversationID || item.Transport != "discord" {
		return out, fmt.Errorf("conversation: Discord source mapping points at a mismatched inbox item")
	}
	return seam.DiscordInboxReceipt{Item: item, Conversation: target, Attachment: attachment, Duplicate: true}, nil
}
