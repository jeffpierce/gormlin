package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func readDiscordDeliveryTx(ctx context.Context, tx catalogReader, id seam.OpaqueID) (seam.DiscordDelivery, error) {
	var d seam.DiscordDelivery
	var endpoint, attachment, conversation, frame, operation, integration, bot, operator, channel string
	var attempted sql.NullString
	var nextAttempt sql.NullString
	var chunksJSON, idsJSON, created, updated string
	var binding, config, revision int64
	err := tx.QueryRow(ctx, `SELECT delivery_id,endpoint_id,attachment_id,conversation_id,frame_id,conversation_sequence,operation_id,
		integration_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,projection_revision,through_sequence,
		chunks_json,remote_message_ids_json,status,attempt_id,attempted_at,next_attempt_at,cause,created_at,updated_at
		FROM discord_frame_deliveries WHERE delivery_id=?`, string(id)).Scan(&d.DeliveryID, &endpoint, &attachment, &conversation,
		&frame, &d.Sequence, &operation, &integration, &bot, &operator, &channel, &binding, &config, &revision,
		&d.ThroughSequence, &chunksJSON, &idsJSON, &d.Status, &d.AttemptID, &attempted, &nextAttempt, &d.Cause, &created, &updated)
	if err != nil {
		return d, err
	}
	d.EndpointID, d.AttachmentID, d.ConversationID, d.FrameID, d.OperationID = seam.OpaqueID(endpoint), seam.OpaqueID(attachment), seam.OpaqueID(conversation), seam.OpaqueID(frame), seam.OpaqueID(operation)
	d.Destination = seam.DiscordDestination{IntegrationID: seam.OpaqueID(integration), BotID: bot, OperatorID: operator, DMChannelID: channel, BindingRev: binding, ConfigRev: config}
	d.ProjectionRev = revision
	d.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return d, err
	}
	d.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal([]byte(chunksJSON), &d.Chunks); err != nil {
		return d, err
	}
	if err = json.Unmarshal([]byte(idsJSON), &d.RemoteMessageIDs); err != nil {
		return d, err
	}
	if d.RemoteMessageIDs == nil {
		d.RemoteMessageIDs = []string{}
	}
	if attempted.Valid {
		d.AttemptedAt, err = time.Parse(time.RFC3339Nano, attempted.String)
	}
	if err == nil && nextAttempt.Valid {
		d.NextAttemptAt, err = time.Parse(time.RFC3339Nano, nextAttempt.String)
	}
	return d, err
}

func sameDiscordDelivery(saved, next seam.DiscordDelivery) bool {
	if saved.DeliveryID != next.DeliveryID || saved.EndpointID != next.EndpointID || saved.AttachmentID != next.AttachmentID ||
		saved.ConversationID != next.ConversationID || saved.FrameID != next.FrameID || saved.Sequence != next.Sequence ||
		saved.OperationID != next.OperationID || saved.Destination != next.Destination || saved.ProjectionRev != next.ProjectionRev ||
		saved.ThroughSequence != next.ThroughSequence || len(next.Chunks) != len(saved.Chunks) || len(next.RemoteMessageIDs) < len(saved.RemoteMessageIDs) {
		return false
	}
	if !reflect.DeepEqual(saved.Chunks, next.Chunks) {
		return false
	}
	for i := range saved.RemoteMessageIDs {
		if saved.RemoteMessageIDs[i] != next.RemoteMessageIDs[i] {
			return false
		}
	}
	return true
}

func recordDiscordDeliveryTx(ctx context.Context, tx *ledger.WriteTx, saved, observed seam.DiscordDelivery) error {
	now := time.Now().UTC()
	if !validDiscordTransition(saved.Status, observed.Status) {
		return catalogError(seam.CodeConversationActionConflict, "discord_delivery_transition", "The Discord delivery cannot move from its saved state to this observation.")
	}
	remoteJSON, err := json.Marshal(observed.RemoteMessageIDs)
	if err != nil {
		return err
	}
	if observed.Status == "delivered" && (len(observed.RemoteMessageIDs) < len(saved.Chunks) || hasEmptyDiscordID(observed.RemoteMessageIDs)) {
		return admissionProtocol("discord_delivery_receipt_incomplete", "A delivered Discord projection must retain every remote message identity.")
	}
	attempted := observed.AttemptedAt
	if attempted.IsZero() {
		attempted = now
	}
	if observed.Status == "sending" {
		if observed.ObservedConfigRevision < saved.Destination.ConfigRev || observed.CredentialGeneration < 1 {
			return admissionProtocol("discord_attempt_identity_missing", "A Discord delivery attempt must record its observed configuration and credential generation.")
		}
		result, execErr := tx.Exec(ctx, `INSERT OR IGNORE INTO discord_delivery_attempts(attempt_id,delivery_id,observed_config_revision,credential_generation,
			status,remote_message_ids_json,cause,started_at) VALUES(?,?,?,?, 'sending', ?, '', ?)`, string(observed.AttemptID),
			string(saved.DeliveryID), observed.ObservedConfigRevision, observed.CredentialGeneration, string(remoteJSON), attempted.Format(time.RFC3339Nano))
		err = execErr
		if err != nil {
			return err
		}
		if n, rowsErr := result.RowsAffected(); rowsErr != nil || n != 1 {
			return admissionProtocol("discord_attempt_reused", "This Discord attempt identity already belongs to another delivery attempt.")
		}
	} else {
		finished := now.Format(time.RFC3339Nano)
		result, execErr := tx.Exec(ctx, `UPDATE discord_delivery_attempts SET status=?,remote_message_ids_json=?,cause=?,finished_at=?
			WHERE attempt_id=? AND delivery_id=? AND observed_config_revision=? AND credential_generation=? AND status='sending'`,
			observed.Status, string(remoteJSON), observed.Cause, finished, string(observed.AttemptID), string(saved.DeliveryID),
			observed.ObservedConfigRevision, observed.CredentialGeneration)
		err = execErr
		if err != nil {
			return err
		}
		if n, rowsErr := result.RowsAffected(); rowsErr != nil || n != 1 {
			return admissionProtocol("discord_attempt_observation_mismatch", "This Discord result does not match its durable in-flight attempt.")
		}
	}
	var nextAttempt any
	if observed.Status == "pending" && !observed.NextAttemptAt.IsZero() {
		nextAttempt = observed.NextAttemptAt.UTC().Format(time.RFC3339Nano)
	}
	_, err = tx.Exec(ctx, `UPDATE discord_frame_deliveries SET status=?,attempt_id=?,attempted_at=?,remote_message_ids_json=?,cause=?,next_attempt_at=?,updated_at=? WHERE delivery_id=?`,
		observed.Status, string(observed.AttemptID), attempted.Format(time.RFC3339Nano), string(remoteJSON), observed.Cause, nextAttempt, now.Format(time.RFC3339Nano), string(saved.DeliveryID))
	if err != nil {
		return err
	}
	if len(observed.RemoteMessageIDs) > 0 {
		if err = persistDiscordRouteMessages(ctx, tx, saved, observed.RemoteMessageIDs, now); err != nil {
			return err
		}
	}
	if observed.Status != "delivered" {
		return tx.Commit()
	}
	projectionIDs, _ := json.Marshal(observed.RemoteMessageIDs)
	_, err = tx.Exec(ctx, `UPDATE discord_stream_projections SET remote_message_ids_json=?,updated_at=? WHERE endpoint_id=? AND integration_id=?
		AND conversation_id=? AND operation_id=? AND binding_revision=? AND projection_revision=?`, string(projectionIDs), now.Format(time.RFC3339Nano),
		string(saved.EndpointID), string(saved.Destination.IntegrationID), string(saved.ConversationID), string(saved.OperationID), saved.Destination.BindingRev, saved.ProjectionRev)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE discord_delivery_cursors SET through_sequence=?,updated_at=? WHERE endpoint_id=? AND integration_id=? AND conversation_id=?
		AND binding_revision=? AND through_sequence<=?`, saved.ThroughSequence, now.Format(time.RFC3339Nano), string(saved.EndpointID),
		string(saved.Destination.IntegrationID), string(saved.ConversationID), saved.Destination.BindingRev, saved.ThroughSequence)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func validDiscordTransition(old, next string) bool {
	switch old {
	case "pending", "failed":
		return next == "sending"
	case "sending":
		return next == "pending" || next == "delivered" || next == "failed" || next == "uncertain"
	case "uncertain":
		return next == "delivered" || next == "failed"
	default:
		return false
	}
}

func hasEmptyDiscordID(ids []string) bool {
	for _, id := range ids {
		if id == "" {
			return true
		}
	}
	return false
}

func persistDiscordRouteMessages(ctx context.Context, tx *ledger.WriteTx, delivery seam.DiscordDelivery, ids []string, now time.Time) error {
	for _, id := range ids {
		_, err := tx.Exec(ctx, `INSERT OR IGNORE INTO discord_route_messages(integration_id,bot_id,dm_channel_id,remote_message_id,conversation_id,attachment_id,created_at)
			VALUES(?,?,?,?,?,?,?)`, string(delivery.Destination.IntegrationID), delivery.Destination.BotID, delivery.Destination.DMChannelID,
			id, string(delivery.ConversationID), string(delivery.AttachmentID), now.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		var conversation, attachment string
		err = tx.QueryRow(ctx, `SELECT conversation_id,attachment_id FROM discord_route_messages WHERE integration_id=? AND bot_id=? AND dm_channel_id=? AND remote_message_id=?`,
			string(delivery.Destination.IntegrationID), delivery.Destination.BotID, delivery.Destination.DMChannelID, id).Scan(&conversation, &attachment)
		if err != nil {
			return err
		}
		if conversation != string(delivery.ConversationID) || attachment != string(delivery.AttachmentID) {
			return catalogError(seam.CodeConversationActionConflict, "discord_remote_message_reused", "A Discord message identity is already mapped to another conversation.")
		}
	}
	return nil
}

func rerouteDiscordDelivery(ctx context.Context, l *ledger.Ledger, endpoint seam.SurfaceEndpoint, deliveryID seam.OpaqueID,
	destination seam.DiscordDestination, commandID seam.OpaqueID) (seam.DiscordDelivery, error) {
	var out seam.DiscordDelivery
	if commandID == "" || validateDiscordDestination(destination) != nil {
		return out, admissionProtocol("discord_reroute_invalid", "Rerouting Discord output requires a command identity and complete new destination.")
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	original, err := readDiscordDeliveryTx(ctx, tx, deliveryID)
	if err != nil {
		return out, err
	}
	if original.EndpointID != endpoint.EndpointID || original.Destination.IntegrationID != destination.IntegrationID || destination.BindingRev <= original.Destination.BindingRev {
		return out, admissionProtocol("discord_reroute_scope", "A Discord reroute must retain this integration and name a newer explicit destination binding.")
	}
	request, _ := json.Marshal(struct {
		Delivery    seam.OpaqueID
		Destination seam.DiscordDestination
	}{deliveryID, destination})
	digestBytes := sha256.Sum256(request)
	digest := hex.EncodeToString(digestBytes[:])
	var oldDigest, priorJSON string
	err = tx.QueryRow(ctx, `SELECT request_digest,receipt_json FROM discord_delivery_reroutes WHERE principal_id=? AND command_id=?`,
		string(endpoint.PrincipalID), string(commandID)).Scan(&oldDigest, &priorJSON)
	if err == nil {
		if oldDigest != digest {
			return out, catalogError(seam.CodeConversationActionConflict, "discord_reroute_reused", "This Discord reroute command identity was already used with different settings.")
		}
		return out, json.Unmarshal([]byte(priorJSON), &out)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if original.Status != "pending" && original.Status != "failed" && original.Status != "uncertain" {
		return out, admissionProtocol("discord_reroute_state", "Only pending, failed, or uncertain Discord output can be explicitly rerouted.")
	}
	if err = prepareDiscordRerouteTx(ctx, tx, original, destination); err != nil {
		return out, err
	}
	out = original
	out.DeliveryID = seam.NewOpaqueID()
	out.Destination = destination
	out.Status = "pending"
	out.AttemptID, out.AttemptedAt, out.Cause = "", time.Time{}, ""
	out.RemoteMessageIDs = []string{}
	for i := range out.Chunks {
		out.Chunks[i].Nonce = discordNonce(out.DeliveryID, i)
	}
	if err = insertReroutedDeliveryTx(ctx, tx, out); err != nil {
		return seam.DiscordDelivery{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return seam.DiscordDelivery{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO discord_delivery_reroutes(principal_id,command_id,request_digest,delivery_id,receipt_json,created_at) VALUES(?,?,?,?,?,?)`,
		string(endpoint.PrincipalID), string(commandID), digest, string(out.DeliveryID), string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return seam.DiscordDelivery{}, err
	}
	return out, tx.Commit()
}

func insertReroutedDeliveryTx(ctx context.Context, tx *ledger.WriteTx, d seam.DiscordDelivery) error {
	chunks, err := json.Marshal(d.Chunks)
	if err != nil {
		return err
	}
	ids, _ := json.Marshal(d.RemoteMessageIDs)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO discord_frame_deliveries(delivery_id,endpoint_id,integration_id,attachment_id,conversation_id,frame_id,conversation_sequence,
		operation_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,projection_revision,through_sequence,chunks_json,remote_message_ids_json,status,cause,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'pending','',?,?)`, string(d.DeliveryID), string(d.EndpointID), string(d.Destination.IntegrationID), string(d.AttachmentID),
		string(d.ConversationID), string(d.FrameID), d.Sequence, string(d.OperationID), d.Destination.BotID, d.Destination.OperatorID, d.Destination.DMChannelID,
		d.Destination.BindingRev, d.Destination.ConfigRev, d.ProjectionRev, d.ThroughSequence, string(chunks), string(ids), now, now)
	return err
}

func discordNonce(id seam.OpaqueID, ordinal int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", string(id), ordinal)))
	return hex.EncodeToString(sum[:12])
}
