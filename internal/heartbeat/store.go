package heartbeat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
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

// Store keeps heartbeat schedules in settings.json (section "heartbeat") and
// occurrences in process memory. Occurrences, resolution history, the revision
// token and due sequence end with the process; the schedules and their
// cadence (next due time) survive.
type Store struct {
	ledger *ledger.Ledger // only for l.Homes(); wave C replaces it with *homes.Homes
	log    *slog.Logger

	mu          sync.Mutex
	loaded      bool
	schedules   map[string]*seam.HeartbeatSchedule
	occurrences map[string]*seam.HeartbeatOccurrence
}

func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log.With("module", "heartbeat"),
		schedules: map[string]*seam.HeartbeatSchedule{}, occurrences: map[string]*seam.HeartbeatOccurrence{}}
}

func (s *Store) valid() error {
	if s == nil || s.ledger == nil {
		return errors.New("heartbeat: store is unavailable")
	}
	return nil
}

type settingsDoc struct {
	Schedules []seam.HeartbeatSchedule `json:"schedules"`
}

// loadLocked reads the saved schedules once. A read failure is returned at the
// point of cause and the load is retried by the next call; nothing is guessed.
func (s *Store) loadLocked() error {
	if s.loaded {
		return nil
	}
	var doc settingsDoc
	found, err := s.ledger.Homes().Settings.Read(settingsSection, &doc)
	if err != nil {
		return fmt.Errorf("heartbeat: read saved schedules: %w", err)
	}
	loaded := map[string]*seam.HeartbeatSchedule{}
	for _, saved := range doc.Schedules {
		saved := saved
		saved.SchemaVersion, saved.Revision = seam.HeartbeatScheduleSchema, 1
		if err := validateScheduleInput(saved.StandingAgentID, saved.Destination, saved.Binding, saved.RouteModel, saved.ExpectedConfigRevision, saved.IntervalSeconds, saved.Prompt, saved.NextDueAt); err != nil {
			return fmt.Errorf("heartbeat: saved schedule %q: %w", saved.ScheduleID, err)
		}
		loaded[string(saved.ScheduleID)] = &saved
	}
	s.schedules, s.loaded = loaded, true
	s.log.Info("heartbeat.schedules_loaded", "found", found, "schedules", len(s.schedules))
	return nil
}

// persistLocked writes the schedule definitions and cadence. Per-process fields
// (revision token, due sequence, last occurrence) are not saved.
func (s *Store) persistLocked() error {
	doc := settingsDoc{Schedules: make([]seam.HeartbeatSchedule, 0, len(s.schedules))}
	for _, item := range s.schedules {
		saved := *item
		saved.Revision, saved.LastDueSequence = 0, 0
		saved.LastOccurrenceID, saved.LastWakeOriginID, saved.LastEnrollmentSequence, saved.LastHoldReason = "", "", 0, ""
		doc.Schedules = append(doc.Schedules, saved)
	}
	sort.Slice(doc.Schedules, func(i, j int) bool { return doc.Schedules[i].ScheduleID < doc.Schedules[j].ScheduleID })
	if err := s.ledger.Homes().Settings.Write(settingsSection, doc); err != nil {
		return fmt.Errorf("heartbeat: save schedules: %w", err)
	}
	return nil
}

// scheduleView returns the schedule with the held reason cleared once its last
// occurrence completed or was released.
func (s *Store) scheduleView(item *seam.HeartbeatSchedule) seam.HeartbeatSchedule {
	out := *item
	if o, ok := s.occurrences[string(out.LastOccurrenceID)]; ok &&
		(o.Resolution == seam.HeartbeatResolutionCompleted || o.Resolution == seam.HeartbeatResolutionOperatorReleased) {
		out.LastHoldReason = ""
	}
	return out
}

func (s *Store) scheduleLocked(principal, id string) (*seam.HeartbeatSchedule, error) {
	item, ok := s.schedules[id]
	if !ok || string(item.PrincipalID) != principal {
		return nil, fmt.Errorf("heartbeat: schedule %q not found", id)
	}
	return item, nil
}

func (s *Store) occurrenceLocked(principal, id string) (*seam.HeartbeatOccurrence, error) {
	o, ok := s.occurrences[id]
	if !ok || string(o.PrincipalID) != principal {
		return nil, fmt.Errorf("heartbeat: occurrence %q not found", id)
	}
	return o, nil
}

func copyOccurrence(o *seam.HeartbeatOccurrence) seam.HeartbeatOccurrence {
	out := *o
	out.ResolutionHistory = append([]seam.HeartbeatResolutionEvent(nil), o.ResolutionHistory...)
	return out
}

// ValidateOccurrenceProducerTx proves the in-process occurrence resource. It
// intentionally does not inspect schedule.enabled: pausing a schedule cannot
// revoke a wake that was already admitted.
func (s *Store) ValidateOccurrenceProducerTx(_ context.Context, _ *ledger.WriteTx, identity seam.WorkProducerIdentity, revision int64) error {
	if err := s.valid(); err != nil {
		return err
	}
	if revision != 1 || identity.Kind != "heartbeat.occurrence" || !validID(identity.ResourceID) || !validID(identity.PrincipalID) || !validID(identity.StandingAgentID) || !validID(identity.ConversationID) {
		return errors.New("heartbeat: occurrence producer identity is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.occurrenceLocked(string(identity.PrincipalID), string(identity.ResourceID))
	if err != nil {
		return err
	}
	if o.Destination.StandingAgentID != identity.StandingAgentID || o.Destination.ConversationID != identity.ConversationID {
		return errors.New("heartbeat: occurrence producer scope mismatch")
	}
	return nil
}
