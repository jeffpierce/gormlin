package heartbeat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

const (
	maxSchedules    = 128
	maxPage         = 100
	maxPromptBytes  = 64 << 10
	maxCauseBytes   = 2048
	maxIdentitySize = 512
	maxHistory      = 64
	settingsSection = "heartbeat"
)

// Store keeps heartbeat schedules in settings.json (section "heartbeat"),
// including their last occurrence (id, due sequence, wake origin, hold reason,
// resolution). Occurrences are in process memory; the last one of each schedule
// is rebuilt from that saved record at load. Older occurrences, the resolution
// history and the revision token end with the process.
type Store struct {
	homes *homes.Homes
	sink  stateSinkRef
	log   *slog.Logger
	// watch raises the scheduler when a schedule changes (next_wake.go).
	watch statewatch.Hub

	mu          sync.Mutex
	loaded      bool
	schedules   map[string]*seam.HeartbeatSchedule
	occurrences map[string]*seam.HeartbeatOccurrence
	// restored names the occurrences reconstructed from a schedule's saved
	// record at load; any wake they name belonged to the earlier process.
	restored    map[string]bool
	savePending bool
	// alertsMoved is set when a bad run began, changed or cleared; the next
	// changed() reports it to the alert view.
	alertsMoved bool
}

func NewStore(l *homes.Homes, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{homes: l, log: log.With("module", "heartbeat"),
		schedules: map[string]*seam.HeartbeatSchedule{}, occurrences: map[string]*seam.HeartbeatOccurrence{}}
}

func (s *Store) valid() error {
	if s == nil || s.homes == nil {
		return errors.New("heartbeat: store is unavailable")
	}
	return nil
}

type settingsDoc struct {
	Schedules []seam.HeartbeatSchedule `json:"schedules"`
	Claims    map[string]claimSnapshot `json:"last_claims,omitempty"`
}

// loadLocked reads the saved schedules once. A read failure is returned at the
// point of cause and the load is retried by the next call; nothing is guessed.
func (s *Store) loadLocked() error {
	if s.loaded {
		return nil
	}
	var doc settingsDoc
	found, err := s.homes.Settings.Read(settingsSection, &doc)
	if err != nil {
		return fmt.Errorf("heartbeat: read saved schedules: %w", err)
	}
	loaded := map[string]*seam.HeartbeatSchedule{}
	for _, saved := range doc.Schedules {
		saved := saved
		saved.SchemaVersion, saved.Revision, saved.Listening = seam.HeartbeatScheduleSchema, 1, nil
		timing, err := NewTiming(saved.IntervalSeconds, saved.Cron, saved.Trigger)
		if err == nil {
			// A saved trigger is read back in its normalized form; its
			// NextDueAt is kept as saved (zero: not due; set: fired, not
			// claimed yet, so it is claimed once). The rest of a saved schedule
			// was checked when it was created and is used as saved.
			saved.Trigger = timing.Trigger()
		}
		if err != nil {
			return fmt.Errorf("heartbeat: saved schedule %q: %w", saved.ScheduleID, err)
		}
		loaded[string(saved.ScheduleID)] = &saved
	}
	s.schedules, s.loaded = loaded, true
	s.restored = make(map[string]bool)
	rebuilt, interrupted, resumed, queued := 0, 0, 0, 0
	for _, item := range s.schedules {
		if ok, unrun := s.rebuildLastSnapshot(item, savedClaimFor(item, doc.Claims)); ok {
			rebuilt++
			if unrun {
				interrupted++
			}
			o := s.occurrences[string(item.LastOccurrenceID)]
			switch {
			case RunEnded(*o):
			case o.WakeOriginID != "":
				queued++
			default:
				resumed++
			}
			if !namesBadRun(item, o) {
				s.noteEndLocked(item, o)
			}
			if unrun {
				s.warnBadEnd(*o)
			}
		}
	}
	s.log.Info("heartbeat.schedules_loaded", "found", found, "schedules", len(s.schedules),
		"occurrences_rebuilt", rebuilt, "interrupted_by_restart", interrupted, "queueing_resumed", resumed, "queued_before_restart", queued)
	return nil
}

// persistLocked writes the schedule definitions, cadence and last-occurrence
// record. Only the revision token is per-process and not saved.
func (s *Store) persistLocked() error {
	var paused []*seam.HeartbeatOccurrence
	doc := settingsDoc{Schedules: make([]seam.HeartbeatSchedule, 0, len(s.schedules)), Claims: make(map[string]claimSnapshot)}
	for _, item := range s.schedules {
		saved := *item
		saved.Revision, saved.Listening = 0, nil // Listening is a read-time projection, never saved
		doc.Schedules = append(doc.Schedules, saved)
		if o := s.occurrences[string(item.LastOccurrenceID)]; o != nil {
			claim := snapshotClaim(*o)
			if !item.Enabled && o.State == seam.HeartbeatOccurrencePending {
				claim.Paused = true
				paused = append(paused, o)
			}
			doc.Claims[string(item.ScheduleID)] = claim
		}
	}
	sort.Slice(doc.Schedules, func(i, j int) bool { return doc.Schedules[i].ScheduleID < doc.Schedules[j].ScheduleID })
	if err := s.homes.Settings.Write(settingsSection, doc); err != nil {
		s.savePending = true
		s.changed()
		return fmt.Errorf("heartbeat: save schedules: %w", err)
	}
	for _, o := range paused {
		o.HoldReason = PausedBeforeQueue
	}
	s.savePending = false
	s.changed()
	return nil
}

// scheduleView returns the schedule with the reason of its last bad run, which
// outlives later runs until one completes. Its trigger is a copy, and Listening
// is nil: the control route fills it from the MCP client.
func (s *Store) scheduleView(item *seam.HeartbeatSchedule) seam.HeartbeatSchedule {
	out := *item
	out.Trigger, out.Listening, out.LastHoldReason = cloneTrigger(item.Trigger), nil, ""
	if item.BadRun != nil {
		out.LastHoldReason = item.BadRun.Reason
	}
	return out
}

func (s *Store) scheduleLocked(principal, id string) (*seam.HeartbeatSchedule, error) {
	item, ok := s.schedules[id]
	if !ok {
		// Plain words on screen; the schedule id is in the caller's log line.
		return nil, seam.TypedError{Code: seam.CodeConfigItemMissing, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         "That schedule no longer exists; it may have been deleted. Create it again to keep it.",
			UnderlyingCause: seam.UnderlyingCause{Source: "heartbeat", Type: "schedule_missing"}}
	}
	return item, nil
}

func (s *Store) occurrenceLocked(principal, id string) (*seam.HeartbeatOccurrence, error) {
	o, ok := s.occurrences[id]
	if !ok {
		return nil, fmt.Errorf("heartbeat: occurrence %q not found", id)
	}
	return o, nil
}

func copyOccurrence(o *seam.HeartbeatOccurrence) seam.HeartbeatOccurrence {
	out := *o
	out.ResolutionHistory = append([]seam.HeartbeatResolutionEvent(nil), o.ResolutionHistory...)
	return out
}

// ValidateOccurrenceProducer proves the in-process occurrence resource. It
// intentionally does not inspect schedule.enabled: pausing a schedule cannot
// revoke a wake that was already admitted.
func (s *Store) ValidateOccurrenceProducer(_ context.Context, identity seam.WorkProducerIdentity, revision int64) error {
	if err := s.valid(); err != nil {
		return err
	}
	if revision != 1 || identity.Kind != "heartbeat.occurrence" || !validID(identity.ResourceID) || !validID(identity.PrincipalID) || !validID(identity.StandingAgentID) || !validID(identity.ConversationID) {
		return errors.New("heartbeat: occurrence producer identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.occurrenceLocked(string(identity.PrincipalID), string(identity.ResourceID))
	return err
}
