package dag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// replayIdent names the command a replay-history refusal is about, so neither
// the agent nor the log has to guess which action "must be reconciled".
type replayIdent struct {
	CommandID string
	RunID     string
	Operation string
	Stage     string
}

func replayIdentOfRequest(req jobfiles.DAGReplayRequest, stage string) replayIdent {
	return replayIdent{CommandID: req.CommandID, RunID: req.RunID, Operation: req.Operation, Stage: stage}
}

// replayIdentOfJob reads the identity from a retained command envelope. A body
// that cannot be decoded leaves the fields empty; the refusal still names the
// stage.
func replayIdentOfJob(job jobfiles.Job, stage string) replayIdent {
	var r jobfiles.DAGReplayRecord
	_ = json.Unmarshal(job.Body, &r)
	return replayIdent{CommandID: r.CommandID, RunID: r.RunID, Operation: r.Operation, Stage: stage}
}

// replayCause is the classified reason history could not be confirmed, in plain
// words, and what would clear it.
type replayCause struct {
	typ, what, clears string
	level             slog.Level
}

func classifyReplayError(err error) replayCause {
	switch {
	case err == nil:
		return replayCause{"replay_not_committed", "the action record changed hands before this call could claim it", "retry the same command_id", slog.LevelWarn}
	case errors.Is(err, jobfiles.ErrRetainedChanged):
		return replayCause{"replay_inventory_busy", "the job files changed on every attempt to read the action history (another run is writing job files)", "retry the same command_id; nothing was recorded or started", slog.LevelWarn}
	case errors.Is(err, jobfiles.ErrWriteUnconfirmed):
		return replayCause{"replay_write_unconfirmed", "an earlier job-file write has an unconfirmed outcome", "retry that original command with its original command_id so it can be reconciled", slog.LevelError}
	case errors.Is(err, jobfiles.ErrDAGReplayUnconfirmed):
		return replayCause{"replay_history_unreadable", "a retained job file is unreadable, misnamed or fails validation, so history cannot be proved complete", "repair or remove the offending job file under the jobs folder (the detail below names the check that failed)", slog.LevelError}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return replayCause{"replay_scan_interrupted", "the request ended while the action history was being read", "retry the same command_id", slog.LevelWarn}
	}
	return replayCause{"replay_storage_failure", "the job store returned an error while reading or writing the action history", "see the detail below and the dag log for the same command_id", slog.LevelError}
}

func boundedDetail(err error) string {
	if err == nil {
		return ""
	}
	d := err.Error()
	if len(d) > 300 {
		d = d[:300] + "..."
	}
	return d
}

// replayStorageError turns a replay-history storage error into a typed refusal
// that names the command and the real cause, and logs the decision point.
func (s *Store) replayStorageError(err error, id replayIdent) error {
	if errors.Is(err, jobfiles.ErrDAGReplayConflict) {
		s.replayLog().Info("DAG command id reused for a different request", "module", "dag", "command_id", id.CommandID, "run_id", id.RunID, "operation", id.Operation, "stage", id.Stage, "effect", "refused; nothing started")
		return conflict("command_reused", fmt.Sprintf("Command ID %q was already used for a different DAG request.", id.CommandID))
	}
	if errors.Is(err, jobfiles.ErrDAGReplayCapacity) {
		s.replayLog().Warn("DAG action history is full", "module", "dag", "command_id", id.CommandID, "run_id", id.RunID, "operation", id.Operation, "stage", id.Stage, "cause", "replay_capacity", "effect", "refused; nothing started", "clears", "raise the DAG replay limits in configuration")
		return held("replay_capacity", fmt.Sprintf("DAG action history is full (command %q was not admitted). Increase its limit before starting another action.", id.CommandID))
	}
	c := classifyReplayError(err)
	detail := boundedDetail(err)
	s.replayLog().Log(context.Background(), c.level, "DAG action history unconfirmed", "module", "dag", "command_id", id.CommandID, "run_id", id.RunID, "operation", id.Operation, "stage", id.Stage, "cause", c.typ, "detail", detail, "effect", "refused", "clears", c.clears)
	msg := fmt.Sprintf("DAG action history could not be confirmed for command %q", id.CommandID)
	if id.RunID != "" {
		msg += fmt.Sprintf(" (run %s)", id.RunID)
	}
	msg += fmt.Sprintf(" at %s: %s. To clear: %s.", id.Stage, c.what, c.clears)
	if detail != "" {
		msg += " Detail: " + detail
	}
	t := typed(seam.CodeDAGHeld, seam.PhaseValidation, c.typ, msg).(seam.TypedError)
	t.UnderlyingCause.Message = c.what
	return t
}

func (s *Store) replayLog() *slog.Logger {
	if s.log != nil {
		return s.log
	}
	return slog.Default()
}
