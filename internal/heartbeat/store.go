package heartbeat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxSchedules    = 128
	maxPage         = 100
	maxPromptBytes  = 64 << 10
	maxCauseBytes   = 2048
	maxIdentitySize = 512
)

type Store struct {
	ledger *ledger.Ledger
	log    *slog.Logger
}

func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log.With("module", "heartbeat")}
}

type queryer interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

func (s *Store) valid() error {
	if s == nil || s.ledger == nil {
		return errors.New("heartbeat: store is unavailable")
	}
	return nil
}

func (s *Store) validTx(tx *ledger.WriteTx) error {
	if err := s.valid(); err != nil {
		return err
	}
	if tx == nil || !tx.BelongsTo(s.ledger) {
		return errors.New("heartbeat: transaction does not belong to store")
	}
	return nil
}

// ValidateOccurrenceProducerTx proves the immutable occurrence resource. It
// intentionally does not inspect schedule.enabled: pausing a schedule cannot
// revoke a wake that was already admitted and enrolled.
func (s *Store) ValidateOccurrenceProducerTx(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity, revision int64) error {
	if err := s.validTx(tx); err != nil {
		return err
	}
	if revision != 1 || identity.Kind != "heartbeat.occurrence" || !validID(identity.ResourceID) || !validID(identity.PrincipalID) || !validID(identity.StandingAgentID) || !validID(identity.ConversationID) {
		return errors.New("heartbeat: occurrence producer identity is invalid")
	}
	o, err := readOccurrence(ctx, tx, string(identity.PrincipalID), string(identity.ResourceID))
	if err != nil {
		return err
	}
	if o.Destination.StandingAgentID != identity.StandingAgentID || o.Destination.ConversationID != identity.ConversationID || o.PrincipalID != identity.PrincipalID {
		return errors.New("heartbeat: occurrence producer scope mismatch")
	}
	return nil
}

func validID(id seam.OpaqueID) bool { return id != "" && len(id) <= maxIdentitySize }

func validCoordinate(c seam.ConversationCoordinate, agent seam.OpaqueID) bool {
	return validID(c.ConversationID) && validID(c.StandingAgentID) && c.StandingAgentID == agent && validID(c.HeadID) && c.Generation >= 0
}

func validBinding(b seam.WorkBindingIntent) bool {
	return validID(b.ModelBindingID) && validID(b.AccountID) && validID(b.RouteInstanceID) && validID(b.RouteTypeID) &&
		b.VendorModelID != "" && len(b.VendorModelID) <= maxIdentitySize && b.ExecutionMode.Valid() &&
		validID(seam.OpaqueID(b.CredentialReferenceID)) && validID(b.CredentialSourceID) && validID(b.BillingLaneID)
}

func validRouteModel(choice *seam.RouteModelCoordinate) bool {
	return choice != nil && choice.RouteModelIntent.Complete() && choice.ProvenanceValid() &&
		len(choice.VendorModelID) <= maxIdentitySize
}

func validSelection(binding seam.WorkBindingIntent, choice *seam.RouteModelCoordinate) bool {
	// A schedule's route is historical provenance only. The shared inbox
	// resolves the conversation's current choice when this occurrence runs.
	if binding == (seam.WorkBindingIntent{}) && choice == nil {
		return true
	}
	if choice == nil {
		return validBinding(binding)
	}
	return binding == (seam.WorkBindingIntent{}) && validRouteModel(choice)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func validateScheduleInput(agent seam.OpaqueID, destination seam.ConversationCoordinate, binding seam.WorkBindingIntent, route *seam.RouteModelCoordinate, revision uint64, interval int64, prompt seam.Content, due time.Time) error {
	if !validID(agent) || !validCoordinate(destination, agent) || !validSelection(binding, route) || revision == 0 || interval < 30 || interval > 365*24*60*60 || due.IsZero() {
		return errors.New("heartbeat: schedule coordinates are invalid")
	}
	raw, err := json.Marshal(prompt)
	if err != nil || len(raw) == 0 || len(raw) > maxPromptBytes {
		return errors.New("heartbeat: prompt exceeds the 64 KiB bound")
	}
	if len(prompt.Blocks) == 0 {
		return errors.New("heartbeat: prompt is empty")
	}
	return nil
}

func stampSchedule(s seam.HeartbeatSchedule, rawDest, rawBinding, rawRouteModel, rawPrompt string) (seam.HeartbeatSchedule, error) {
	if err := json.Unmarshal([]byte(rawDest), &s.Destination); err != nil {
		return s, errors.New("heartbeat: saved destination is corrupt")
	}
	if err := json.Unmarshal([]byte(rawBinding), &s.Binding); err != nil {
		return s, errors.New("heartbeat: saved binding is corrupt")
	}
	if rawRouteModel != "" {
		var choice seam.RouteModelCoordinate
		if err := json.Unmarshal([]byte(rawRouteModel), &choice); err != nil {
			return s, errors.New("heartbeat: saved route/model choice is corrupt")
		}
		s.RouteModel = &choice
	}
	if err := json.Unmarshal([]byte(rawPrompt), &s.Prompt); err != nil {
		return s, errors.New("heartbeat: saved prompt is corrupt")
	}
	s.SchemaVersion = seam.HeartbeatScheduleSchema
	if err := validateScheduleInput(s.StandingAgentID, s.Destination, s.Binding, s.RouteModel, s.ExpectedConfigRevision, s.IntervalSeconds, s.Prompt, s.NextDueAt); err != nil {
		return s, err
	}
	return s, nil
}

func readSchedule(ctx context.Context, q queryer, principal, id string) (seam.HeartbeatSchedule, error) {
	var s seam.HeartbeatSchedule
	var dest, binding, routeModel, prompt, next, created, updated string
	var enabled int
	var lastOccurrence, lastOrigin sql.NullString
	var lastEnrollment sql.NullInt64
	err := q.QueryRow(ctx, `SELECT schedule_id,revision,standing_agent_id,destination_json,binding_json,COALESCE(route_model_json,''),expected_config_revision,interval_seconds,prompt_json,enabled,next_due_at,last_due_sequence,last_occurrence_id,last_wake_origin_id,last_enrollment_sequence,
		CASE WHEN EXISTS (SELECT 1 FROM heartbeat_occurrences o WHERE o.principal_id=heartbeat_schedules.principal_id AND o.occurrence_id=heartbeat_schedules.last_occurrence_id AND o.resolution IN ('completed','operator_released')) THEN '' ELSE last_hold_reason END,
		created_at,updated_at FROM heartbeat_schedules WHERE principal_id=? AND schedule_id=?`, principal, id).
		Scan(&s.ScheduleID, &s.Revision, &s.StandingAgentID, &dest, &binding, &routeModel, &s.ExpectedConfigRevision, &s.IntervalSeconds, &prompt, &enabled, &next, &s.LastDueSequence, &lastOccurrence, &lastOrigin, &lastEnrollment, &s.LastHoldReason, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("heartbeat: schedule %q not found", id)
	}
	if err != nil {
		return s, err
	}
	s.PrincipalID = seam.OpaqueID(principal)
	if enabled != 0 && enabled != 1 {
		return s, errors.New("heartbeat: saved enabled state is corrupt")
	}
	s.Enabled = enabled == 1
	s.NextDueAt, err = time.Parse(time.RFC3339Nano, next)
	if err != nil {
		return s, errors.New("heartbeat: saved next due time is corrupt")
	}
	s.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return s, errors.New("heartbeat: saved created time is corrupt")
	}
	s.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return s, errors.New("heartbeat: saved updated time is corrupt")
	}
	if lastOccurrence.Valid {
		s.LastOccurrenceID = seam.OpaqueID(lastOccurrence.String)
	}
	if lastOrigin.Valid {
		s.LastWakeOriginID = seam.OpaqueID(lastOrigin.String)
	}
	if lastEnrollment.Valid {
		s.LastEnrollmentSequence = lastEnrollment.Int64
	}
	return stampSchedule(s, dest, binding, routeModel, prompt)
}

func readOccurrence(ctx context.Context, q queryer, principal, id string) (seam.HeartbeatOccurrence, error) {
	var o seam.HeartbeatOccurrence
	var dest, binding, routeModel, prompt, due, created, updated, resolution, hold string
	var ref, wake sql.NullString
	var enrollment sql.NullInt64
	err := q.QueryRow(ctx, `SELECT occurrence_id,schedule_id,schedule_revision,due_sequence,due_at,destination_json,binding_json,COALESCE(route_model_json,''),expected_config_revision,qualified_config_revision,prompt_json,state,resolution,resolution_revision,resolution_reference_id,hold_reason,wake_origin_id,enrollment_sequence,created_at,updated_at FROM heartbeat_occurrences WHERE principal_id=? AND occurrence_id=?`, principal, id).
		Scan(&o.OccurrenceID, &o.ScheduleID, &o.ScheduleRevision, &o.DueSequence, &due, &dest, &binding, &routeModel, &o.ExpectedConfigRevision, &o.QualifiedConfigRevision, &prompt, &o.State, &resolution, &o.ResolutionRevision, &ref, &hold, &wake, &enrollment, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return o, fmt.Errorf("heartbeat: occurrence %q not found", id)
	}
	if err != nil {
		return o, err
	}
	o.PrincipalID = seam.OpaqueID(principal)
	if err = json.Unmarshal([]byte(dest), &o.Destination); err != nil {
		return o, errors.New("heartbeat: saved occurrence destination is corrupt")
	}
	if err = json.Unmarshal([]byte(binding), &o.Binding); err != nil {
		return o, errors.New("heartbeat: saved occurrence binding is corrupt")
	}
	if routeModel != "" {
		var choice seam.RouteModelCoordinate
		if err = json.Unmarshal([]byte(routeModel), &choice); err != nil {
			return o, errors.New("heartbeat: saved occurrence route/model choice is corrupt")
		}
		o.RouteModel = &choice
	}
	if err = json.Unmarshal([]byte(prompt), &o.Prompt); err != nil {
		return o, errors.New("heartbeat: saved occurrence prompt is corrupt")
	}
	o.DueAt, err = time.Parse(time.RFC3339Nano, due)
	if err != nil {
		return o, errors.New("heartbeat: saved occurrence due time is corrupt")
	}
	o.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return o, errors.New("heartbeat: saved occurrence created time is corrupt")
	}
	o.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return o, errors.New("heartbeat: saved occurrence updated time is corrupt")
	}
	o.SchemaVersion, o.Resolution, o.HoldReason = seam.HeartbeatOccurrenceSchema, seam.HeartbeatResolution(resolution), hold
	if ref.Valid {
		o.ResolutionReferenceID = seam.OpaqueID(ref.String)
	}
	if wake.Valid {
		o.WakeOriginID = seam.OpaqueID(wake.String)
	}
	if enrollment.Valid {
		o.EnrollmentSequence = enrollment.Int64
	}
	rows, e := q.Query(ctx, `SELECT revision,command_id,resolution,reference_id,hold_reason,created_at FROM heartbeat_occurrence_resolutions WHERE principal_id=? AND occurrence_id=? ORDER BY revision ASC LIMIT 64`, principal, id)
	if e != nil {
		return o, e
	}
	defer rows.Close()
	for rows.Next() {
		var event seam.HeartbeatResolutionEvent
		var resolutionName, reference, hold, stamp string
		if e = rows.Scan(&event.Revision, &event.CommandID, &resolutionName, &reference, &hold, &stamp); e != nil {
			return o, e
		}
		event.Resolution, event.ReferenceID, event.HoldReason = seam.HeartbeatResolution(resolutionName), seam.OpaqueID(reference), hold
		event.CreatedAt, e = time.Parse(time.RFC3339Nano, stamp)
		if e != nil {
			return o, errors.New("heartbeat: saved resolution time is corrupt")
		}
		o.ResolutionHistory = append(o.ResolutionHistory, event)
	}
	if e = rows.Err(); e != nil {
		return o, e
	}
	return o, nil
}
