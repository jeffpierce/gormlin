package heartbeat

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// Subscribe returns a signal raised whenever a schedule or its last
// occurrence changes: every create, update, pause, resume, delete, claim,
// enrollment and resolution is saved through persistLocked, which reports it
// (changed).
func (s *Store) Subscribe() *statewatch.Signal {
	return s.watch.Subscribe()
}

// NextWake is what the scheduler waits for. due is the earliest next due time
// of an enabled schedule that can be claimed: one whose last occurrence is
// settled (an open occurrence blocks its schedule until it is). awaiting is
// whether a schedule's last occurrence is enrolled and waits on its wake's
// result, which the scheduler reads when the conversation's work changes.
// A zero due means nothing is due on the clock; a trigger notice raises the
// store signal when it makes a schedule due (Fire persists).
func (s *Store) NextWake(_ context.Context, principal seam.OpaqueID) (due time.Time, awaiting bool, err error) {
	if err = s.valid(); err != nil {
		return due, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.loadLocked(); err != nil {
		return due, false, err
	}
	for _, item := range s.schedules {
		if item.PrincipalID != principal {
			continue
		}
		if s.occurrenceOpen(string(principal), string(item.ScheduleID)) {
			if o := s.occurrences[string(item.LastOccurrenceID)]; o != nil && o.WakeOriginID != "" && o.Resolution == "" {
				awaiting = true
			}
			continue
		}
		// A zero NextDueAt is a trigger schedule nothing has fired: not due,
		// so it never sets (or shortens) the wait.
		if item.Enabled && !item.NextDueAt.IsZero() && (due.IsZero() || item.NextDueAt.Before(due)) {
			due = item.NextDueAt
		}
	}
	return due, awaiting, nil
}
