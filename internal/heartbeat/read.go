package heartbeat

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func pageLimit(limit int) (int, error) {
	if limit == 0 {
		return maxPage, nil
	}
	if limit < 1 || limit > maxPage {
		return 0, errors.New("heartbeat: page limit must be between 1 and 100")
	}
	return limit, nil
}

func (s *Store) Read(ctx context.Context, principal, id seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	if err := s.valid(); err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	if !validID(principal) || !validID(id) {
		return seam.HeartbeatSchedule{}, errors.New("heartbeat: read identity is invalid")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	defer tx.Close()
	return readSchedule(ctx, tx, string(principal), string(id))
}

// ReadScheduleTx reads the frozen schedule inside a caller-owned writer.
func (s *Store) ReadScheduleTx(ctx context.Context, tx *ledger.WriteTx, principal, id seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	if err := s.validTx(tx); err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	if !validID(principal) || !validID(id) {
		return seam.HeartbeatSchedule{}, errors.New("heartbeat: schedule identity is invalid")
	}
	return readSchedule(ctx, tx, string(principal), string(id))
}

func (s *Store) List(ctx context.Context, principal seam.OpaqueID, cursor string, limit int) (out seam.HeartbeatSchedulePage, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) || len(cursor) > maxIdentitySize {
		return out, errors.New("heartbeat: list identity is invalid")
	}
	limit, err = pageLimit(limit)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT schedule_id FROM heartbeat_schedules WHERE principal_id=? AND schedule_id>? ORDER BY schedule_id ASC LIMIT ?`, principal, cursor, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	ids := make([]string, 0, limit+1)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return out, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	out.HasMore = len(ids) > limit
	if out.HasMore {
		ids = ids[:limit]
	}
	out.Schedules = make([]seam.HeartbeatSchedule, 0, len(ids))
	for _, id := range ids {
		item, e := readSchedule(ctx, tx, string(principal), id)
		if e != nil {
			return out, e
		}
		out.Schedules = append(out.Schedules, item)
	}
	if out.HasMore && len(ids) > 0 {
		out.NextCursor = string(out.Schedules[len(out.Schedules)-1].ScheduleID)
	}
	return out, nil
}

func (s *Store) ReadOccurrence(ctx context.Context, principal, id seam.OpaqueID) (seam.HeartbeatOccurrence, error) {
	if err := s.valid(); err != nil {
		return seam.HeartbeatOccurrence{}, err
	}
	if !validID(principal) || !validID(id) {
		return seam.HeartbeatOccurrence{}, errors.New("heartbeat: occurrence identity is invalid")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.HeartbeatOccurrence{}, err
	}
	defer tx.Close()
	return readOccurrence(ctx, tx, string(principal), string(id))
}

// ReadOccurrenceTx keeps operator release and scheduler admission on one
// ledger snapshot. The caller owns transaction lifetime and commit.
func (s *Store) ReadOccurrenceTx(ctx context.Context, tx *ledger.WriteTx, principal, id seam.OpaqueID) (seam.HeartbeatOccurrence, error) {
	if err := s.validTx(tx); err != nil {
		return seam.HeartbeatOccurrence{}, err
	}
	if !validID(principal) || !validID(id) {
		return seam.HeartbeatOccurrence{}, errors.New("heartbeat: occurrence identity is invalid")
	}
	return readOccurrence(ctx, tx, string(principal), string(id))
}

func (s *Store) ListOccurrences(ctx context.Context, principal, scheduleID seam.OpaqueID, cursor string, limit int) (out seam.HeartbeatOccurrencePage, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) || !validID(scheduleID) || len(cursor) > maxIdentitySize {
		return out, errors.New("heartbeat: occurrence list identity is invalid")
	}
	limit, err = pageLimit(limit)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	cursorSequence := int64(0)
	if cursor != "" {
		cursorSequence, err = occurrenceCursorSequence(ctx, tx, string(principal), string(scheduleID), cursor)
		if err != nil {
			return out, err
		}
	}
	rows, err := tx.Query(ctx, `SELECT occurrence_id FROM heartbeat_occurrences WHERE principal_id=? AND schedule_id=? AND due_sequence>? ORDER BY due_sequence ASC LIMIT ?`, principal, scheduleID, cursorSequence, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	ids := make([]string, 0, limit+1)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return out, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	out.HasMore = len(ids) > limit
	if out.HasMore {
		ids = ids[:limit]
	}
	out.Occurrences = make([]seam.HeartbeatOccurrence, 0, len(ids))
	for _, id := range ids {
		item, e := readOccurrence(ctx, tx, string(principal), id)
		if e != nil {
			return out, e
		}
		out.Occurrences = append(out.Occurrences, item)
	}
	if out.HasMore && len(ids) > 0 {
		out.NextCursor = string(out.Occurrences[len(out.Occurrences)-1].OccurrenceID)
	}
	return out, nil
}

func occurrenceCursorSequence(ctx context.Context, tx queryer, principal, scheduleID, cursor string) (int64, error) {
	var sequence int64
	err := tx.QueryRow(ctx, `SELECT due_sequence FROM heartbeat_occurrences WHERE principal_id=? AND schedule_id=? AND occurrence_id=?`, principal, scheduleID, cursor).Scan(&sequence)
	if err == nil {
		return sequence, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var ownerPrincipal, ownerSchedule string
	err = tx.QueryRow(ctx, `SELECT principal_id,schedule_id FROM heartbeat_occurrences WHERE occurrence_id=?`, cursor).Scan(&ownerPrincipal, &ownerSchedule)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("heartbeat: occurrence cursor was not found")
	}
	if err != nil {
		return 0, err
	}
	if ownerPrincipal != principal || ownerSchedule != scheduleID {
		return 0, errors.New("heartbeat: occurrence cursor belongs to another schedule")
	}
	return 0, errors.New("heartbeat: occurrence cursor is invalid")
}
