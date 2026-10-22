package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StreamCompactionPolicy bounds one compaction pass. Only operations that
// completed and were settled at least SettledFor ago are touched: a live or
// recently finished turn keeps every frame for pages that are catching up.
type StreamCompactionPolicy struct {
	SettledFor      time.Duration
	MaxOperations   int
	MaxDeliveryRows int
	Now             func() time.Time
}

// StreamCompactionPass is the receipt for one pass.
type StreamCompactionPass struct {
	Operations         int64 `json:"operations"`
	Frames             int64 `json:"frames"`
	PayloadBytes       int64 `json:"payload_bytes"`
	Deliveries         int64 `json:"deliveries"`
	DetachedDeliveries int64 `json:"detached_deliveries"`
	// HeldForDiscord counts settled operations left whole because an active
	// Discord delivery cursor has not yet projected past them.
	HeldForDiscord int64         `json:"held_for_discord"`
	Remaining      bool          `json:"remaining"`
	Duration       time.Duration `json:"duration"`
	FinishedAt     time.Time     `json:"finished_at"`
}

// Text and reasoning deltas of a completed operation are redundant once its
// terminal result and committed transcript pair exist: hydration never
// replays a completed operation, and the transcript and the (file-hydrated)
// result frame carry the final content. Discord projection reads the deltas
// while it streams, so an operation an active Discord cursor has not yet
// projected past is held (discordCursorHeld) and taken by a later pass; a
// cursor that comes back later (Main switched back, an operator reroute)
// projects the hydrated result body. Tool events, lifecycle events,
// accepted/result/error frames and every frame of an unfinished, failed,
// cancelled or uncertain operation stay (action log, review, worker and
// interrupted-turn recovery read them).
const settledDeltaPredicate = `operation_id=? AND schema_version=? AND event_key LIKE 'stream:%'
	AND json_extract(payload_json,'$.event_type') IN ('content.delta','reasoning.delta')`

const discordDeliveryGuard = ` AND NOT EXISTS(SELECT 1 FROM discord_frame_deliveries x WHERE x.frame_id=conversation_frames.frame_id)`

// discordCursorHeld is true for operation o while an active Discord cursor
// on its conversation is behind the operation's last frame.
const discordCursorHeld = `EXISTS(SELECT 1 FROM discord_delivery_cursors k WHERE k.conversation_id=o.conversation_id AND k.active=1
	AND k.through_sequence<(SELECT COALESCE(MAX(f.conversation_sequence),0) FROM conversation_frames f WHERE f.operation_id=o.operation_id))`

// compactionGuards are the Discord predicates; both are empty on a ledger
// without the Discord tables.
type compactionGuards struct {
	frames, cursor string
}

type streamCompactionCandidate struct {
	operationID    string
	conversationID string
}

type operationCompaction struct {
	frames, bytes, deliveries int64
	first, last               sql.NullInt64
}

// CompactSettledStreams removes the content/reasoning delta frames of
// settled completed operations, records one durable receipt row per
// operation, and drops delivery intents that can never be delivered (closed
// attachments or endpoints). Each operation is its own short transaction so
// chat writes interleave with a large catch-up.
func (s *Store) CompactSettledStreams(ctx context.Context, policy StreamCompactionPolicy) (StreamCompactionPass, error) {
	started := time.Now()
	var pass StreamCompactionPass
	if policy.MaxOperations <= 0 {
		policy.MaxOperations = 100
	}
	if policy.MaxDeliveryRows <= 0 {
		policy.MaxDeliveryRows = 50000
	}
	now := time.Now
	if policy.Now != nil {
		now = policy.Now
	}
	cutoff := now().Add(-policy.SettledFor).UTC().Format(time.RFC3339Nano)
	guard, err := s.discordDeliveryGuard(ctx)
	if err != nil {
		return pass, err
	}
	candidates, more, held, err := s.settledStreamCandidates(ctx, cutoff, policy.MaxOperations, guard)
	if err != nil {
		return pass, fmt.Errorf("conversation: select settled streams: %w", err)
	}
	pass.Remaining, pass.HeldForDiscord = more, held
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			pass.Remaining = true
			break
		}
		result, compacted, err := s.compactOperationStream(ctx, candidate, guard)
		if err != nil {
			return pass, fmt.Errorf("conversation: compact operation %s: %w", candidate.operationID, err)
		}
		if !compacted {
			continue
		}
		pass.Operations++
		pass.Frames += result.frames
		pass.PayloadBytes += result.bytes
		pass.Deliveries += result.deliveries
		s.log.Debug("conversation.journal.compacted", "module", "conversation", "operation_id", candidate.operationID,
			"conversation_id", candidate.conversationID, "frames_removed", result.frames, "payload_bytes_removed", result.bytes,
			"deliveries_removed", result.deliveries, "first_sequence", result.first.Int64, "last_sequence", result.last.Int64)
	}
	detached, moreDetached, err := s.pruneDetachedDeliveries(ctx, policy.MaxDeliveryRows)
	pass.DetachedDeliveries = detached
	pass.Remaining = pass.Remaining || moreDetached
	pass.Duration, pass.FinishedAt = time.Since(started), time.Now().UTC()
	if err != nil {
		return pass, fmt.Errorf("conversation: prune detached deliveries: %w", err)
	}
	return pass, nil
}

func (s *Store) discordDeliveryGuard(ctx context.Context) (compactionGuards, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return compactionGuards{}, err
	}
	defer tx.Close()
	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table'
		AND name IN ('discord_frame_deliveries','discord_delivery_cursors')`).Scan(&count); err != nil {
		return compactionGuards{}, err
	}
	if count < 2 {
		return compactionGuards{}, nil
	}
	return compactionGuards{frames: discordDeliveryGuard, cursor: " AND NOT " + discordCursorHeld}, nil
}

const settledCandidateWhere = `FROM operations o JOIN dispatch_intents d ON d.operation_id=o.operation_id
	WHERE o.state='completed' AND d.active=0 AND d.state IN ('completed','recovered_completed')
	AND o.terminal_at IS NOT NULL AND o.terminal_at<?
	AND NOT EXISTS(SELECT 1 FROM conversation_frame_compactions c WHERE c.operation_id=o.operation_id)`

// settledStreamCandidates selects settled operations no Discord cursor is
// still waiting on and counts the ones held for Discord. A held operation
// gets no receipt row, so a later pass takes it once the cursor moves on.
func (s *Store) settledStreamCandidates(ctx context.Context, cutoff string, limit int, guard compactionGuards) ([]streamCompactionCandidate, bool, int64, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, false, 0, err
	}
	defer tx.Close()
	var held int64
	if guard.cursor != "" {
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) `+settledCandidateWhere+` AND `+discordCursorHeld, cutoff).Scan(&held); err != nil {
			return nil, false, 0, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT o.operation_id,o.conversation_id `+settledCandidateWhere+guard.cursor+`
		ORDER BY o.terminal_at,o.operation_id LIMIT ?`, cutoff, limit+1)
	if err != nil {
		return nil, false, held, err
	}
	defer rows.Close()
	out := make([]streamCompactionCandidate, 0, limit)
	for rows.Next() {
		var c streamCompactionCandidate
		if err := rows.Scan(&c.operationID, &c.conversationID); err != nil {
			return nil, false, held, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, false, held, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, held, nil
}

func (s *Store) compactOperationStream(ctx context.Context, c streamCompactionCandidate, guard compactionGuards) (operationCompaction, bool, error) {
	var out operationCompaction
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, false, err
	}
	defer tx.Rollback()
	// Re-check under the writer: the operation is settled-completed, was not
	// compacted by a concurrent pass, and no Discord cursor fell behind it.
	var state string
	err = tx.QueryRow(ctx, `SELECT o.state FROM operations o JOIN dispatch_intents d ON d.operation_id=o.operation_id
		WHERE o.operation_id=? AND d.active=0 AND d.state IN ('completed','recovered_completed')
		AND NOT EXISTS(SELECT 1 FROM conversation_frame_compactions c WHERE c.operation_id=o.operation_id)`+guard.cursor, c.operationID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && state != "completed") {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	predicate := settledDeltaPredicate + guard.frames
	args := []any{c.operationID, seam.SchemaStreamEvent}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*),COALESCE(SUM(length(CAST(payload_json AS BLOB))),0),MIN(conversation_sequence),MAX(conversation_sequence)
		FROM conversation_frames WHERE `+predicate, args...).Scan(&out.frames, &out.bytes, &out.first, &out.last); err != nil {
		return out, false, err
	}
	if out.frames > 0 {
		result, err := tx.Exec(ctx, `DELETE FROM frame_deliveries WHERE frame_id IN (SELECT frame_id FROM conversation_frames WHERE `+predicate+`)`, args...)
		if err != nil {
			return out, false, err
		}
		out.deliveries, _ = result.RowsAffected()
		result, err = tx.Exec(ctx, `DELETE FROM conversation_frames WHERE `+predicate, args...)
		if err != nil {
			return out, false, err
		}
		if removed, _ := result.RowsAffected(); removed != out.frames {
			return out, false, fmt.Errorf("removed %d delta frames, counted %d", removed, out.frames)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_frame_compactions(operation_id,conversation_id,compacted_at,frames_removed,payload_bytes_removed,deliveries_removed,first_sequence,last_sequence)
		VALUES(?,?,?,?,?,?,?,?)`, c.operationID, c.conversationID, time.Now().UTC().Format(time.RFC3339Nano),
		out.frames, out.bytes, out.deliveries, out.first, out.last); err != nil {
		return out, false, err
	}
	if err := tx.Commit(); err != nil {
		return out, false, err
	}
	return out, true, nil
}

// pruneDetachedDeliveries removes delivery intents addressed to attachments
// that can never receive them again: the attachment or its endpoint closed,
// or the endpoint was re-minted at a later generation. Batches keep each
// writer hold short.
func (s *Store) pruneDetachedDeliveries(ctx context.Context, budget int) (int64, bool, error) {
	const batch = 5000
	var removed int64
	for removed < int64(budget) {
		if ctx.Err() != nil {
			return removed, true, nil
		}
		tx, err := s.ledger.BeginWrite(ctx)
		if err != nil {
			return removed, false, err
		}
		result, err := tx.Exec(ctx, `DELETE FROM frame_deliveries WHERE rowid IN (
			SELECT d.rowid FROM frame_deliveries d JOIN conversation_attachments a ON a.attachment_id=d.attachment_id
			LEFT JOIN surface_endpoints e ON e.endpoint_id=a.endpoint_id
			WHERE a.closed=1 OR e.endpoint_id IS NULL OR e.closed=1 OR e.endpoint_generation<>a.endpoint_generation
			LIMIT ?)`, batch)
		if err != nil {
			_ = tx.Rollback()
			return removed, false, err
		}
		if err := tx.Commit(); err != nil {
			return removed, false, err
		}
		count, _ := result.RowsAffected()
		removed += count
		if count < batch {
			return removed, false, nil
		}
	}
	return removed, true, nil
}
