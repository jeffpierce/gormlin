package heartbeat

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// claimSnapshot is the last schedule fire's immutable provenance in settings.
// It is not a delivery ledger: wakes, revisions and resolution history stay local.
type claimSnapshot struct {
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
	return claimSnapshot{o.OccurrenceID, o.ScheduleID, o.PrincipalID, o.ScheduleRevision, o.DueSequence, o.DueAt, o.Destination, o.Binding, o.RouteModel, o.ExpectedConfigRevision, o.QualifiedConfigRevision, o.Prompt, o.CreatedAt}
}

func (c claimSnapshot) apply(o *seam.HeartbeatOccurrence) {
	if c.OccurrenceID == "" {
		return
	}
	o.ScheduleRevision, o.DueAt, o.Destination = c.ScheduleRevision, c.DueAt, c.Destination
	o.Binding, o.RouteModel, o.Prompt = c.Binding, c.RouteModel, c.Prompt
	o.ExpectedConfigRevision, o.QualifiedConfigRevision, o.CreatedAt = c.ExpectedConfigRevision, c.QualifiedConfigRevision, c.CreatedAt
}

func validateSavedClaims(schedules map[string]*seam.HeartbeatSchedule, claims map[string]claimSnapshot) error {
	for id, c := range claims {
		s := schedules[id]
		if s == nil || c.ScheduleID != s.ScheduleID || c.PrincipalID != s.PrincipalID || c.OccurrenceID != s.LastOccurrenceID || c.OccurrenceID == "" || c.DueSequence != s.LastDueSequence || c.ScheduleRevision <= 0 || c.DueAt.IsZero() || c.CreatedAt.IsZero() || !validCoordinate(c.Destination, c.Destination.StandingAgentID) {
			return fmt.Errorf("heartbeat: last claim provenance does not match schedule %q", id)
		}
	}
	return nil
}

// RestartProvenance is process-local proof, not a guessed missing wake handle.
// exact is false for older settings whose claim-time coordinates were not saved.
func (s *Store) RestartProvenance(principal, occurrence seam.OpaqueID) (restarted, exact bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.occurrences[string(occurrence)]
	if o == nil || o.PrincipalID != principal {
		return false, false
	}
	exact, restarted = s.rebuilt[string(occurrence)]
	return restarted, exact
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

// RememberRestartedWake adopts only the committed transcript's exact wake ID.
// The caller has matched the immutable occurrence source reference.
func (s *Store) RememberRestartedWake(principal, occurrence, wake seam.OpaqueID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.occurrences[string(occurrence)]
	if o == nil || o.PrincipalID != principal || !s.rebuilt[string(occurrence)] || !validID(wake) {
		return fmt.Errorf("heartbeat: restarted wake provenance is unavailable")
	}
	if o.WakeOriginID != "" && o.WakeOriginID != wake {
		return fmt.Errorf("heartbeat: transcript wake conflicts with retained occurrence")
	}
	o.WakeOriginID = wake
	if schedule := s.schedules[string(o.ScheduleID)]; schedule != nil && schedule.LastOccurrenceID == occurrence {
		schedule.LastWakeOriginID = wake
	}
	return nil
}
