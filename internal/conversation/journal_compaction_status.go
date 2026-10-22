package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// JournalFootprint counts what the conversation journal holds now and what
// compaction has removed so far. It reads counts only, never frame bodies.
type JournalFootprint struct {
	Frames              int64 `json:"frames"`
	StreamFrames        int64 `json:"stream_frames"`
	Deliveries          int64 `json:"deliveries"`
	CompactedOperations int64 `json:"compacted_operations"`
	CompactedFrames     int64 `json:"compacted_frames"`
	CompactedBytes      int64 `json:"compacted_payload_bytes"`
}

// ReadJournalFootprint is the host-diagnostics view of the journal size.
func (s *Store) ReadJournalFootprint(ctx context.Context) (JournalFootprint, error) {
	var out JournalFootprint
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err := tx.QueryRow(ctx, `SELECT COUNT(*),COALESCE(SUM(schema_version=?),0) FROM conversation_frames`, seam.SchemaStreamEvent).
		Scan(&out.Frames, &out.StreamFrames); err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM frame_deliveries`).Scan(&out.Deliveries); err != nil {
		return out, err
	}
	err = tx.QueryRow(ctx, `SELECT COUNT(*),COALESCE(SUM(frames_removed),0),COALESCE(SUM(payload_bytes_removed),0) FROM conversation_frame_compactions`).
		Scan(&out.CompactedOperations, &out.CompactedFrames, &out.CompactedBytes)
	return out, err
}
