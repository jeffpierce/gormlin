package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RecordConversationNotice(ctx context.Context, coord seam.AttachmentCoordinate, notice seam.ConversationNotice, eventID seam.OpaqueID) (seam.ConversationNotice, error) {
	if eventID == "" || notice.Code == "" || notice.Message == "" {
		return notice, admissionProtocol("notice_empty", "An error notice needs its event identity and cause.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return notice, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, coord.Endpoint); err != nil {
		return notice, err
	}
	current, err := coordinateTx(ctx, tx, coord.ConversationID)
	if err != nil {
		return notice, err
	}
	var raw string
	err = tx.QueryRow(ctx, `SELECT n.body_json FROM conversation_notices n JOIN conversation_notice_events e ON e.notice_id=n.notice_id WHERE e.event_id=? AND n.principal_id=? AND n.conversation_id=?`, eventID, coord.Endpoint.PrincipalID, coord.ConversationID).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &notice)
		return notice, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return notice, err
	}
	// Group the condition at its actual operation, retaining every occurrence.
	// An old page may have no anchor; resolve the current active owner on host.
	if notice.AnchorOperationID == "" {
		var operation string
		err = tx.QueryRow(ctx, "SELECT operation_id FROM dispatch_intents WHERE conversation_id=? AND active=1 ORDER BY accepted_at LIMIT 1", coord.ConversationID).Scan(&operation)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return notice, err
		}
		notice.AnchorOperationID = seam.OpaqueID(operation)
	}
	keyRaw, _ := json.Marshal([]string{notice.Code, notice.Message, string(notice.AnchorOperationID)})
	key := string(keyRaw)
	err = tx.QueryRow(ctx, "SELECT body_json FROM conversation_notices WHERE conversation_id=? AND principal_id=? AND condition_key=?", coord.ConversationID, coord.Endpoint.PrincipalID, key).Scan(&raw)
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &notice); err != nil {
			return notice, err
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		notice.NoticeID, notice.ConversationID, notice.Generation = seam.NewOpaqueID(), coord.ConversationID, int64(current.Generation)
		var sequence int64
		if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(conversation_sequence),0) FROM conversation_frames WHERE conversation_id=?", coord.ConversationID).Scan(&sequence); err != nil {
			return notice, err
		}
		notice.Sequence = float64(sequence) + 0.5
		notice.Occurrences = nil
	} else {
		return notice, err
	}
	notice.Occurrences = append(notice.Occurrences, seam.ConversationNoticeOccurrence{EventID: eventID, ObservedAt: time.Now().UTC()})
	body, err := json.Marshal(notice)
	if err != nil {
		return notice, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_notices(notice_id,conversation_id,principal_id,condition_key,body_json) VALUES(?,?,?,?,?)
		ON CONFLICT(notice_id) DO UPDATE SET body_json=excluded.body_json`, notice.NoticeID, coord.ConversationID, coord.Endpoint.PrincipalID, key, string(body))
	if err != nil {
		return notice, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO conversation_notice_events(event_id,notice_id) VALUES(?,?)", eventID, notice.NoticeID); err != nil {
		return notice, err
	}
	if err = tx.Commit(); err != nil {
		return notice, err
	}
	s.log.Info("conversation.notice.recorded", "module", "conversation", "conversation_id", coord.ConversationID, "notice_id", notice.NoticeID, "operation_id", notice.AnchorOperationID, "code", notice.Code, "occurrences", len(notice.Occurrences))
	return notice, nil
}

func (s *Store) ListConversationNotices(ctx context.Context, coord seam.AttachmentCoordinate) ([]seam.ConversationNotice, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if err = requireEndpointTx(ctx, tx, coord.Endpoint); err != nil {
		return nil, err
	}
	current, err := coordinateTx(ctx, tx, coord.ConversationID)
	if err != nil {
		return nil, err
	}
	var active int
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dispatch_intents WHERE conversation_id=? AND active=1", coord.ConversationID).Scan(&active); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT body_json FROM conversation_notices WHERE conversation_id=? AND principal_id=? ORDER BY rowid", coord.ConversationID, coord.Endpoint.PrincipalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.ConversationNotice{}
	for rows.Next() {
		var raw string
		var notice seam.ConversationNotice
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &notice); err != nil {
			return nil, err
		}
		busy := notice.Code == string(seam.CodeConversationBusy) || strings.Contains(strings.ToLower(notice.Message), "conversation is busy")
		notice.Historical = (busy && active == 0) || int64(current.Generation) > notice.Generation
		out = append(out, notice)
	}
	return out, rows.Err()
}
