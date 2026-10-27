package heartbeat

import (
	"context"
	"errors"
	"sort"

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

func (s *Store) Read(_ context.Context, principal, id seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	if err := s.valid(); err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	if !validID(principal) || !validID(id) {
		return seam.HeartbeatSchedule{}, errors.New("heartbeat: read identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	item, err := s.scheduleLocked(string(principal), string(id))
	if err != nil {
		return seam.HeartbeatSchedule{}, err
	}
	return s.scheduleView(item), nil
}

// ReadScheduleTx and ReadOccurrenceTx keep their transaction parameter for
// wave C to delete; they read the same in-process state as Read.
func (s *Store) ReadScheduleTx(ctx context.Context, _ *ledger.WriteTx, principal, id seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	return s.Read(ctx, principal, id)
}

func (s *Store) List(_ context.Context, principal seam.OpaqueID, cursor string, limit int) (out seam.HeartbeatSchedulePage, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) || len(cursor) > maxIdentitySize {
		return out, errors.New("heartbeat: list identity is invalid")
	}
	if limit, err = pageLimit(limit); err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return out, err
	}
	ids := make([]string, 0, len(s.schedules))
	for id, item := range s.schedules {
		if item.PrincipalID == principal && id > cursor {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if out.HasMore = len(ids) > limit; out.HasMore {
		ids = ids[:limit]
	}
	out.Schedules = make([]seam.HeartbeatSchedule, 0, len(ids))
	for _, id := range ids {
		out.Schedules = append(out.Schedules, s.scheduleView(s.schedules[id]))
	}
	if out.HasMore && len(ids) > 0 {
		out.NextCursor = string(out.Schedules[len(out.Schedules)-1].ScheduleID)
	}
	return out, nil
}

func (s *Store) ReadOccurrence(_ context.Context, principal, id seam.OpaqueID) (seam.HeartbeatOccurrence, error) {
	if err := s.valid(); err != nil {
		return seam.HeartbeatOccurrence{}, err
	}
	if !validID(principal) || !validID(id) {
		return seam.HeartbeatOccurrence{}, errors.New("heartbeat: occurrence identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.occurrenceLocked(string(principal), string(id))
	if err != nil {
		return seam.HeartbeatOccurrence{}, err
	}
	return copyOccurrence(o), nil
}

func (s *Store) ReadOccurrenceTx(ctx context.Context, _ *ledger.WriteTx, principal, id seam.OpaqueID) (seam.HeartbeatOccurrence, error) {
	return s.ReadOccurrence(ctx, principal, id)
}

func (s *Store) ListOccurrences(_ context.Context, principal, scheduleID seam.OpaqueID, cursor string, limit int) (out seam.HeartbeatOccurrencePage, err error) {
	if err = s.valid(); err != nil {
		return out, err
	}
	if !validID(principal) || !validID(scheduleID) || len(cursor) > maxIdentitySize {
		return out, errors.New("heartbeat: occurrence list identity is invalid")
	}
	if limit, err = pageLimit(limit); err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cursorSequence := int64(0)
	if cursor != "" {
		c, ok := s.occurrences[cursor]
		if !ok {
			return out, errors.New("heartbeat: occurrence cursor was not found")
		}
		if c.PrincipalID != principal || c.ScheduleID != scheduleID {
			return out, errors.New("heartbeat: occurrence cursor belongs to another schedule")
		}
		cursorSequence = c.DueSequence
	}
	var rows []*seam.HeartbeatOccurrence
	for _, o := range s.occurrences {
		if o.PrincipalID == principal && o.ScheduleID == scheduleID && o.DueSequence > cursorSequence {
			rows = append(rows, o)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].DueSequence < rows[j].DueSequence })
	if out.HasMore = len(rows) > limit; out.HasMore {
		rows = rows[:limit]
	}
	out.Occurrences = make([]seam.HeartbeatOccurrence, 0, len(rows))
	for _, o := range rows {
		out.Occurrences = append(out.Occurrences, copyOccurrence(o))
	}
	if out.HasMore && len(rows) > 0 {
		out.NextCursor = string(rows[len(rows)-1].OccurrenceID)
	}
	return out, nil
}
