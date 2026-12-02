package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The terminal job event: one canonical unit event (diag.StartUnit) per
// terminal transition of a command job, written from a defer by the function
// that commits the transition, after the job file write returned. It replaces
// the job's lifecycle lines (admitted, launch-claimed, running, settled), the
// per-write "job file written" line and the per-report "job output coverage
// recorded" line: everything those said is a field here, or is in the job file.
//
// The unit is the store's settlement, not the job's process: elapsed_ms is the
// settlement's own time and fields.job_ms is the job's, admission to terminal.
// A job that ran and exited non-zero is the job's result, not a Gormlin fault,
// so the unit is completed and the job's outcome, reason and exit are fields;
// the cause group says why the job did not succeed.
const (
	unitJobSettle           = "job.settle"
	unitJobResolveResources = "job.resolve_resources"
)

// lockedLoad takes the job's mutation admission and the store lock, then reads
// target's job file. On success the caller holds both and must
// defer s.unlockMutation(finish); on failure neither is held. wait is the time
// spent getting both.
func (s *Store) lockedLoad(ctx context.Context, target seam.JobTarget) (body, func(), time.Duration, error) {
	started := time.Now()
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return body{}, nil, time.Since(started), err
	}
	s.mu.Lock()
	wait := time.Since(started)
	held := false
	defer func() {
		if !held { // a failed or panicking read releases both
			s.unlockMutation(finish)
		}
	}()
	b, err := s.load(target)
	if err != nil {
		return body{}, nil, wait, err
	}
	held = true
	return b, finish, wait, nil
}

// startTerminalUnit starts the terminal unit for target. operation is the
// producer's operation id, empty when the job file could not be read.
func (s *Store) startTerminalUnit(ctx context.Context, kind string, target seam.JobTarget, operation seam.OpaqueID) *diag.Unit {
	_, unit := diag.StartUnit(ctx, s.log, diag.UnitSpec{Kind: kind, OperationID: operation})
	unit.Set("job_id", string(target.JobID))
	unit.Set("job_attempt_id", string(target.JobAttemptID))
	return unit
}

// recordTerminal writes the committed terminal record onto unit.
func recordTerminal(unit *diag.Unit, r seam.JobRecord, report jobfiles.WriteReport) {
	p := r.Producer
	unit.Set("principal_id", string(p.PrincipalID))
	unit.Set("host_id", string(p.HostID))
	unit.Set("tool_call_id", string(p.ToolCallID))
	unit.Set("producer_kind", p.Kind)
	if p.Upstream != nil && p.Upstream.RunID != "" {
		unit.Set("run_id", string(p.Upstream.RunID))
		unit.Set("task_id", string(p.Upstream.TaskID))
	}
	unit.Set("job_state", string(r.State))
	unit.Set("job_outcome", string(r.Outcome))
	unit.Set("job_reason", r.ReasonCode)
	unit.Set("control_revision", r.ControlRevision)
	unit.Set("cancel_requested", r.CancelRequested)
	unit.Set("shutdown_requested", r.ShutdownRequested)
	unit.Set("external_outcome_unconfirmed", r.ExternalOutcomeUnconfirmed)
	if !r.CreatedAt.IsZero() && !r.UpdatedAt.IsZero() {
		unit.Set("job_ms", r.UpdatedAt.Sub(r.CreatedAt).Milliseconds())
	}
	recordExit(unit, r)
	if o := r.Output; o != nil {
		unit.Set("output_retained_bytes", o.RetainedBytes)
		unit.Set("output_dropped_bytes", o.DroppedBytes)
		unit.Set("output_durable_through", o.DurableThrough)
		unit.Set("output_closed", o.Closed)
		unit.Set("output_drain_complete", o.DrainComplete)
		unit.Set("output_unobserved_tail", o.UnobservedTail)
		unit.Count("output_loss_reasons", int64(len(o.LossReasons)))
	}
	recordWrite(unit, report)
	if r.Outcome != seam.JobSucceeded && (r.ReasonCode != "" || r.Cause != "") {
		// Why the job did not succeed. Detail is the record's bounded cause
		// text; diag bounds and redacts it again when it writes the event.
		unit.SetCause(seam.Cause{Source: "jobs", Type: r.ReasonCode, Detail: r.Cause})
	}
}

func recordExit(unit *diag.Unit, r seam.JobRecord) {
	if r.Process != nil {
		unit.Set("pid", r.Process.PID)
	}
	if r.Exit == nil {
		unit.Set("exit_observed", false)
		return
	}
	unit.Set("exit_observed", true)
	unit.Set("root_exited", r.Exit.RootExited)
	if r.Exit.RootExitCode != nil {
		unit.Set("exit_code", *r.Exit.RootExitCode)
	}
	unit.Set("group_empty", r.Exit.GroupEmpty)
	unit.Set("exit_drain_complete", r.Exit.OutputDrainComplete)
	// Descendants that left the job object (gormlin_bugs:537): group_empty
	// alone cannot speak for them.
	unit.Set("escaped_seen", len(r.Exit.EscapedSeen))
	if len(r.Exit.EscapedSeen) > 0 {
		unit.Set("escaped", r.Exit.EscapedSeen)
		unit.Set("escaped_killed", r.Exit.EscapedKilled)
		unit.Set("escaped_survived", r.Exit.EscapedSurvived)
	}
}

func recordWrite(unit *diag.Unit, report jobfiles.WriteReport) {
	if !report.Committed {
		return
	}
	unit.Set("job_file_bytes", report.Bytes)
	unit.AddStage("file_lock_wait", report.LockWait+report.SameFileWait)
	unit.AddStage("file_write", report.EnvelopeWrite)
	unit.AddStage("file_index", report.IndexUpdate)
}

// endTerminalFailure names how a terminal transition that returned err ended.
// A store refusal (bad evidence, wrong owner, missing job) is refused with no
// effect. A store failure (the job file could not be read or written) failed;
// once the write was attempted the file may have been replaced, so its effect
// is unknown. The cause keeps the store's code and the whole wrapped chain.
func endTerminalFailure(unit *diag.Unit, err error, wrote bool) {
	if err == nil {
		return
	}
	var je *Error
	if !errors.As(err, &je) {
		// A context end or another error: diag derives outcome and cause from it.
		// Before the terminal write (cancelled waiting for mutation admission or
		// the owner operation) nothing was changed; once the write was attempted
		// the file may have been replaced.
		if wrote {
			unit.SetEffect(seam.EffectUnknown)
		} else {
			unit.SetEffect(seam.EffectNone)
		}
		return
	}
	c := seam.Cause{Code: je.Code, Source: "jobs", Type: "refused", Detail: je.Message, Phase: seam.PhaseValidation}
	for next := je.cause; next != nil && len(c.Chain) < 8; next = errors.Unwrap(next) {
		c.Chain = append(c.Chain, next.Error())
	}
	switch {
	case wrote:
		c.Type, c.Phase = "job_file_write", seam.PhaseCommit
		unit.SetOutcome(seam.UnitOutcomeFailed)
		unit.SetEffect(seam.EffectUnknown)
	case je.cause != nil:
		c.Type, c.Phase = "job_file_read", seam.PhaseUnspecified
		unit.SetOutcome(seam.UnitOutcomeFailed)
		unit.SetEffect(seam.EffectNone)
	default:
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetEffect(seam.EffectNone)
	}
	unit.SetCause(c)
}
