package heartbeatruntime

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// releaseTrace correlates one explicit operator release of a heartbeat
// occurrence. Release is the only path that advances a schedule past work this
// host did not observe settle: an unadmitted wake is withdrawn through the
// receipted wake stop, and a held occurrence with no wake is resolved directly.
// agent-continuity.v1.md requires that advance to be receipted rather than
// inferred, so every branch records its exact decision point here.
//
// These fields are bounded identities, revisions and causes only. Heartbeat
// prompt bodies, instruction text, transcripts and credentials are never
// logged, and the occurrence prompt is deliberately absent from attrs().
type releaseTrace struct {
	log          *slog.Logger
	commandID    seam.OpaqueID
	occurrenceID seam.OpaqueID
	expected     int64
	occurrence   seam.HeartbeatOccurrence
	observed     bool
}

func (s *Service) releaseTrace(cmd seam.HeartbeatReleaseCommand) *releaseTrace {
	var log *slog.Logger
	if s != nil {
		log = s.Logger
	}
	return &releaseTrace{log: log, commandID: cmd.CommandID, occurrenceID: cmd.OccurrenceID, expected: cmd.ExpectedResolutionRevision}
}

// observe records the durable occurrence this release actually read. It is
// called for both the pre-writer read and the recheck inside the writer so a
// refusal names the state that caused it rather than the requested coordinate.
func (t *releaseTrace) observe(o seam.HeartbeatOccurrence) {
	if t == nil {
		return
	}
	t.occurrence, t.observed = o, true
}

func (t *releaseTrace) attrs(extra ...any) []any {
	out := []any{
		"module", string(seam.ModuleHeartbeat),
		"command_id", t.commandID,
		"occurrence_id", t.occurrenceID,
		"expected_resolution_revision", t.expected,
	}
	if t.observed {
		o := t.occurrence
		out = append(out,
			"schedule_id", o.ScheduleID,
			"schedule_revision", o.ScheduleRevision,
			"due_sequence", o.DueSequence,
			"occurrence_state", string(o.State),
			"prior_resolution", string(o.Resolution),
			"prior_resolution_revision", o.ResolutionRevision,
			"hold_reason", o.HoldReason,
			"wake_origin_id", o.WakeOriginID,
			"standing_agent_id", o.Destination.StandingAgentID,
			"conversation_id", o.Destination.ConversationID,
			"qualified_config_revision", o.QualifiedConfigRevision,
		)
		if o.EnrollmentSequence > 0 {
			out = append(out, "legacy_enrollment_sequence", o.EnrollmentSequence)
		}
	}
	return append(out, extra...)
}

// releaseRefusedByDesign lists the release decisions that are the product's
// own answer to an invalid or ill-timed request, not a failed dependency.
var releaseRefusedByDesign = map[string]bool{
	"command_invalid": true, "interrupted_requires_recovery": true, "shared_batch_active": true,
	"wake_already_admitted": true, "unadmitted_not_held": true,
}

// refused explains why this release did not advance the schedule. The wake
// remains pending and the occurrence remains open, so the next scan still
// declines to generate further provider work for the same schedule.
func (t *releaseTrace) refused(decision string, err error) {
	if t == nil || t.log == nil {
		return
	}
	cause := ""
	if err != nil {
		cause = err.Error()
	}
	if releaseRefusedByDesign[decision] {
		// An operator release the product declined with a clear message back.
		t.log.Info("heartbeat.release_refused", t.attrs("decision", decision, "advanced", false, "cause", cause, "receipt", true)...)
		return
	}
	t.log.Warn("heartbeat.release_refused", t.attrs("decision", decision, "advanced", false, "cause", cause, "effect", "schedule not advanced; wake stays pending")...)
}

// withdrawn records the receipted wake withdrawal that made the advance legal.
// The stop receipt is the durable evidence; this line only correlates it.
func (t *releaseTrace) withdrawn(stop seam.WakeStopReply) {
	if t == nil || t.log == nil {
		return
	}
	var operation, receipt seam.OpaqueID
	if stop.Stop != nil {
		operation, receipt = stop.Stop.OperationID, stop.Stop.ReceiptID
	}
	t.log.Info("heartbeat.wake_withdrawn", t.attrs("receipt", true,
		"disposition", stop.Disposition, "stop_operation_id", operation, "stop_receipt_id", receipt)...)
}

// released records the committed resolution. reference is the exact receipt or
// stop receipt the resolution was bound to, never a newly invented identity.
func (t *releaseTrace) released(decision string, resolution seam.HeartbeatResolution, reference seam.OpaqueID, reason string) {
	if t == nil || t.log == nil {
		return
	}
	t.log.Info("heartbeat.occurrence_released", t.attrs("receipt", true, "decision", decision,
		"resolution", string(resolution), "reference_id", reference, "reason", reason, "advanced", true)...)
}
