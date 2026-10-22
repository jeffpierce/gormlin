package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// LatestConversationAttempt returns the newest admitted conversation request,
// including a currently active one. Internal compaction requests remain in
// accounting but are not the conversation's user-context measurement.
func (s *Store) LatestConversationAttempt(ctx context.Context, conversationID seam.OpaqueID) (*seam.UsageAttemptView, error) {
	views, err := s.RecentConversationAttempts(ctx, conversationID, 1)
	if err != nil || len(views) == 0 {
		return nil, err
	}
	return &views[0], nil
}

// RecentConversationAttempts returns up to limit newest admitted conversation
// requests, newest first, with the same filter as LatestConversationAttempt.
func (s *Store) RecentConversationAttempts(ctx context.Context, conversationID seam.OpaqueID, limit int) ([]seam.UsageAttemptView, error) {
	if conversationID == "" {
		return nil, errors.New("context conversation is required")
	}
	if limit < 1 {
		return nil, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT projection_json FROM usage_attempts WHERE conversation_id=?
	 AND COALESCE(json_extract(attribution_json,'$.purpose'),'') <> 'context_compaction'
	 ORDER BY admitted_ns DESC,attempt_id DESC LIMIT ?`, string(conversationID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var views []seam.UsageAttemptView
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var view seam.UsageAttemptView
		if err = json.Unmarshal([]byte(raw), &view); err != nil {
			return nil, err
		}
		if view.Attribution.ConversationID != conversationID {
			return nil, errors.New("context attempt scope mismatch")
		}
		views = append(views, view)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range views {
		if err = restoreContextObservationID(ctx, tx, &views[i]); err != nil {
			return nil, err
		}
	}
	return views, nil
}

func restoreContextObservationID(ctx context.Context, tx *ledger.ReadTx, view *seam.UsageAttemptView) error {
	if view.LastObservation != nil && view.LastObservationID == "" {
		// Older projections did not retain which event backs LastObservation.
		// Rejoin its canonical event key so late, unpromoted evidence cannot be
		// mistaken for the observation currently shown by the context meter.
		key, keyErr := observationKey(*view.LastObservation)
		if keyErr != nil {
			return keyErr
		}
		lookupErr := tx.QueryRow(ctx, `SELECT event_id FROM usage_observations WHERE attempt_id=? AND event_key=?`,
			string(view.Attribution.AttemptID), key).Scan(&view.LastObservationID)
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
	}
	return nil
}
