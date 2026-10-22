package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type discordHistoryReader interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) ReadDiscordDeliveryHistory(ctx context.Context, endpoint seam.SurfaceEndpoint,
	query seam.DiscordDeliveryHistoryQuery) (seam.DiscordDeliveryHistoryPage, error) {
	out := seam.DiscordDeliveryHistoryPage{Items: []seam.DiscordDeliveryHistoryItem{}}
	limit := query.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return out, admissionProtocol("discord_history_limit", "Discord delivery history page size must be between 1 and 100.")
	}
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer read.Close()
	if err = requireEndpointTx(ctx, read, endpoint); err != nil {
		return out, err
	}
	var rows *sql.Rows
	if query.BeforeDeliveryID == "" {
		rows, err = read.Query(ctx, `SELECT delivery_id FROM discord_frame_deliveries WHERE endpoint_id=? ORDER BY created_at DESC,delivery_id DESC LIMIT ?`, string(endpoint.EndpointID), limit+1)
	} else {
		var created string
		err = read.QueryRow(ctx, `SELECT created_at FROM discord_frame_deliveries WHERE endpoint_id=? AND delivery_id=?`,
			string(endpoint.EndpointID), string(query.BeforeDeliveryID)).Scan(&created)
		if errors.Is(err, sql.ErrNoRows) {
			return out, admissionProtocol("discord_history_cursor_unknown", "The Discord delivery history cursor is no longer available.")
		}
		if err != nil {
			return out, err
		}
		rows, err = read.Query(ctx, `SELECT delivery_id FROM discord_frame_deliveries WHERE endpoint_id=? AND (created_at<? OR (created_at=? AND delivery_id<?)) ORDER BY created_at DESC,delivery_id DESC LIMIT ?`,
			string(endpoint.EndpointID), created, created, string(query.BeforeDeliveryID), limit+1)
	}
	if err != nil {
		return out, err
	}
	ids := make([]seam.OpaqueID, 0, limit+1)
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	for _, id := range ids {
		item, readErr := readDiscordHistoryItem(ctx, read, id)
		if readErr != nil {
			return out, readErr
		}
		out.Items = append(out.Items, item)
	}
	if more && len(ids) > 0 {
		out.NextBeforeDeliveryID = ids[len(ids)-1]
	}
	return out, nil
}

func readDiscordHistoryItem(ctx context.Context, q discordHistoryReader, id seam.OpaqueID) (seam.DiscordDeliveryHistoryItem, error) {
	item := seam.DiscordDeliveryHistoryItem{Attempts: []seam.DiscordDeliveryAttemptReceipt{}}
	delivery, err := readDiscordDeliveryTx(ctx, q, id)
	if err != nil {
		return item, err
	}
	item.Delivery = delivery
	rows, err := q.Query(ctx, `SELECT attempt_id,status,observed_config_revision,credential_generation,remote_message_ids_json,cause,started_at,finished_at
		FROM discord_delivery_attempts WHERE delivery_id=? ORDER BY started_at,attempt_id`, string(id))
	if err != nil {
		return item, err
	}
	defer rows.Close()
	for rows.Next() {
		var receipt seam.DiscordDeliveryAttemptReceipt
		var ids, started string
		var finished sql.NullString
		if err = rows.Scan(&receipt.AttemptID, &receipt.Status, &receipt.ObservedConfigRevision, &receipt.CredentialGeneration,
			&ids, &receipt.Cause, &started, &finished); err != nil {
			return item, err
		}
		if err = json.Unmarshal([]byte(ids), &receipt.RemoteMessageIDs); err != nil {
			return item, err
		}
		if receipt.RemoteMessageIDs == nil {
			receipt.RemoteMessageIDs = []string{}
		}
		receipt.StartedAt, err = time.Parse(time.RFC3339Nano, started)
		if err != nil {
			return item, err
		}
		if finished.Valid {
			receipt.FinishedAt, err = time.Parse(time.RFC3339Nano, finished.String)
			if err != nil {
				return item, err
			}
		}
		item.Attempts = append(item.Attempts, receipt)
	}
	return item, rows.Err()
}
