package heartbeat

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PausedBeforeQueue survives a quick Resume. Only the inbox can say whether
// the claim was actually queued before Pause, so settle it on the next pass.
const PausedBeforeQueue = "paused_before_queue"

// claimSnapshot is the last schedule fire's saved claim in settings.
// It is not a delivery ledger: wakes, revisions and resolution history stay local.
type claimSnapshot struct {
	Paused                  bool                        `json:"paused_before_queue,omitempty"`
	OccurrenceID            seam.OpaqueID               `json:"occurrence_id"`
	ScheduleID              seam.OpaqueID               `json:"schedule_id"`
	PrincipalID             seam.OpaqueID               `json:"principal_id"`
	ScheduleRevision        int64                       `json:"schedule_revision"`
	DueSequence             int64                       `json:"due_sequence"`
	DueAt                   time.Time                   `json:"due_at"`
	Destination             seam.ConversationCoordinate `json:"destination"`
	Binding                 seam.WorkBindingIntent      `json:"binding,omitzero"`
	RouteModel              *seam.RouteModelCoordinate  `json:"route_model,omitempty"`
	ExpectedConfigRevision  uint64                      `json:"expected_config_revision"`
	QualifiedConfigRevision uint64                      `json:"qualified_config_revision"`
	Prompt                  seam.Content                `json:"prompt"`
	CreatedAt               time.Time                   `json:"created_at"`
}

func snapshotClaim(o seam.HeartbeatOccurrence) claimSnapshot {
	return claimSnapshot{o.State == seam.HeartbeatOccurrencePending && o.HoldReason == PausedBeforeQueue, o.OccurrenceID, o.ScheduleID, o.PrincipalID, o.ScheduleRevision, o.DueSequence, o.DueAt, o.Destination, o.Binding, o.RouteModel, o.ExpectedConfigRevision, o.QualifiedConfigRevision, o.Prompt, o.CreatedAt}
}

func (c claimSnapshot) apply(o *seam.HeartbeatOccurrence) {
	if c.OccurrenceID == "" {
		return
	}
	o.ScheduleRevision, o.DueAt, o.Destination = c.ScheduleRevision, c.DueAt, c.Destination
	o.Binding, o.RouteModel, o.Prompt = c.Binding, c.RouteModel, c.Prompt
	o.ExpectedConfigRevision, o.QualifiedConfigRevision, o.CreatedAt = c.ExpectedConfigRevision, c.QualifiedConfigRevision, c.CreatedAt
}

// savedClaimFor is the saved claim snapshot of a schedule's last occurrence,
// or none when the saved snapshot belongs to an older occurrence.
func savedClaimFor(s *seam.HeartbeatSchedule, claims map[string]claimSnapshot) claimSnapshot {
	c := claims[string(s.ScheduleID)]
	if c.OccurrenceID == "" || c.OccurrenceID != s.LastOccurrenceID {
		return claimSnapshot{}
	}
	return c
}

// SavedRelease checks only the last occurrence retained by each schedule.
// An older occurrence has no saved resolution, even if still in the queue.
func (s *Store) SavedRelease(occurrence seam.OpaqueID) (seam.OpaqueID, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return "", false, err
	}
	for _, schedule := range s.schedules {
		if schedule.LastOccurrenceID == occurrence {
			return schedule.ScheduleID, schedule.LastResolution == seam.HeartbeatResolutionOperatorReleased, nil
		}
	}
	return "", false, nil
}

// RestoredOccurrence reports whether this process reconstructed the occurrence
// from a schedule's saved record at load, so any wake handle it names belonged
// to the earlier process. It is memory ownership, not a re-qualification. An
// open one whose wake is back in the inbox is adopted (AdoptOccurrence).
func (s *Store) RestoredOccurrence(principal, occurrence seam.OpaqueID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.occurrences[string(occurrence)]
	if o == nil || o.PrincipalID != principal {
		return false
	}
	return s.restored[string(occurrence)]
}

// AdoptOccurrence makes a restored occurrence this process's own: its wake is
// in this process's inbox, so what becomes of it is read there from now on.
func (s *Store) AdoptOccurrence(occurrence seam.OpaqueID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.restored, string(occurrence))
}

// RetryPendingSave catches up settings without re-admitting work. The exact
// occurrence/wake join remains authoritative in this process while disk fails.
func (s *Store) RetryPendingSave(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.savePending {
		return nil
	}
	return s.persistLocked()
}
