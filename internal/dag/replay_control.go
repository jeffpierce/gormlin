package dag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type controlReplayKey struct{}

func controlReplayFromContext(ctx context.Context) *runControlReplayMarker {
	marker, _ := ctx.Value(controlReplayKey{}).(*runControlReplayMarker)
	return marker
}

func attachControlReplayMarker(ctx context.Context, run *runDoc, result seam.DAGMutation) {
	marker := controlReplayFromContext(ctx)
	if marker == nil {
		return
	}
	marker.Result = result
	marker.RecoveryActor = mutationRecoveryActor(result)
	if run.ControlReplay == nil {
		run.ControlReplay = make(map[string]*runControlReplayMarker)
	}
	run.ControlReplay[marker.IntentJobID] = marker
}

// preEffectControlRefusal names an authenticated target refusal that is
// proven to precede any DAG mutation or external effect.
type preEffectControlRefusal struct{ cause seam.TypedError }

func (e preEffectControlRefusal) Error() string { return e.cause.Error() }
func (e preEffectControlRefusal) Unwrap() error { return e.cause }

// This wrapper is used only at the original lock-acquisition branch, before
// the control callback, run writer, child admission, or worktree can start.
type controlNotStarted struct{ cause error }

func (e controlNotStarted) Error() string { return e.cause.Error() }
func (e controlNotStarted) Unwrap() error { return e.cause }

func (s *Store) qualifyReplayControlTarget(cmd seam.DAGTaskCommand) error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	job, archived, err := jobs.ReadRetained(string(cmd.RunID))
	if errors.Is(err, os.ErrNotExist) {
		return preEffectControlRefusal{invalid("run_missing", "The DAG run does not exist.").(seam.TypedError)}
	}
	if err != nil {
		return held("control_target_unconfirmed", "The DAG run could not be qualified; no control effect was started.")
	}
	var run runDoc
	if job.Kind != kindDAG || job.ID != string(cmd.RunID) || json.Unmarshal(job.Body, &run) != nil || run.RunID != cmd.RunID || run.Principal == "" {
		return held("control_target_unconfirmed", "The DAG run could not be qualified; no control effect was started.")
	}
	if archived || run.Principal != string(cmd.Endpoint.PrincipalID) {
		return preEffectControlRefusal{invalid("run_missing", "The DAG run does not exist.").(seam.TypedError)}
	}
	return nil
}

func (s *Store) controlDAGReplay(ctx context.Context, cmd seam.DAGTaskCommand) (seam.DAGMutation, error) {
	if cmd.Endpoint.PrincipalID == "" || !boundedDAGText(string(cmd.Endpoint.PrincipalID), 512) || cmd.CommandID == "" || !boundedDAGText(string(cmd.CommandID), 512) {
		return seam.DAGMutation{}, invalid("replay_identity", "The original DAG caller and command are required.")
	}
	if s.conversations == nil {
		return seam.DAGMutation{}, held("replay_caller_unavailable", "The DAG caller cannot be qualified.")
	}
	if err := s.conversations.ValidateDAGReplayEndpoint(ctx, cmd.Endpoint); err != nil {
		return seam.DAGMutation{}, err
	}
	if cmd.FromAgent {
		if cmd.Actor == nil {
			return seam.DAGMutation{}, held("replay_caller_unavailable", "The original DAG tool caller is unavailable.")
		}
		if err := s.conversations.ValidateDAGReplayActor(ctx, *cmd.Actor, cmd.Endpoint); err != nil {
			return seam.DAGMutation{}, err
		}
	} else if cmd.Actor != nil {
		return seam.DAGMutation{}, invalid("replay_caller", "The DAG tool caller does not match this action.")
	}
	if cmd.Recovery != nil {
		if err := s.conversations.ValidateDAGReplayActor(ctx, cmd.Recovery.Actor, cmd.Endpoint); err != nil {
			return seam.DAGMutation{}, err
		}
		if _, err := s.validateRecovery(ctx, *cmd.Recovery, false); err != nil {
			return seam.DAGMutation{}, err
		}
	}
	request, err := canonicalDAGControlRequest(cmd)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	req := jobfiles.DAGReplayRequest{PrincipalID: string(cmd.Endpoint.PrincipalID), CommandID: string(cmd.CommandID), Operation: string(cmd.Action), RunID: string(cmd.RunID), CanonicalRequest: request}
	begin, err := s.findOrBeginReplay(ctx, req)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	if !begin.Created {
		if begin.Record.Phase == "intent" {
			return s.reconcileControlReplay(ctx, begin, request)
		}
		return decodeReplayOutcome(begin.Record)
	}
	if validation := validateControlStatic(cmd); validation != nil {
		if err := s.finishControlRefusal(ctx, begin.Job, validation); err != nil {
			return seam.DAGMutation{}, err
		}
		return seam.DAGMutation{}, validation
	}
	marker := &runControlReplayMarker{IntentJobID: begin.Job.ID, PrincipalID: cmd.Endpoint.PrincipalID, CommandID: cmd.CommandID, Request: bytes.Clone(request)}
	out, err := s.controlDAGCurrent(context.WithValue(ctx, controlReplayKey{}, marker), cmd)
	if err != nil {
		var unstarted controlNotStarted
		if errors.As(err, &unstarted) {
			jobs, jobsErr := s.jobs()
			if jobsErr != nil {
				return seam.DAGMutation{}, jobsErr
			}
			var release jobfiles.DAGReplayCompletion
			if releaseErr := jobs.ReleaseDAGReplayUnstarted(ctx, begin.Job, &release); releaseErr != nil || !release.Committed {
				return seam.DAGMutation{}, s.replayStorageError(releaseErr, replayIdentOfJob(begin.Job, "release_unstarted"))
			}
			return seam.DAGMutation{}, err
		}
		var refusal preEffectControlRefusal
		var write *runWriteDispositionError
		if errors.As(err, &refusal) || ((cmd.Action == seam.DAGActionStopRun || cmd.Action == seam.DAGActionCancel || cmd.Action == seam.DAGActionAcceptAnyway || cmd.Action == seam.DAGActionCancelTask) && errors.As(err, &write) && !write.AttemptedHere) {
			if saved := s.finishControlRefusal(ctx, begin.Job, err); saved != nil {
				return seam.DAGMutation{}, saved
			}
		}
		return seam.DAGMutation{}, err
	}
	if err = s.finishReplay(ctx, begin.Job, replayMutationOutcome(&out)); err != nil {
		return seam.DAGMutation{}, err
	}
	return out, nil
}

func (s *Store) finishControlRefusal(ctx context.Context, job jobfiles.Job, original error) error {
	var typed seam.TypedError
	if !errors.As(original, &typed) {
		return held("refusal_unconfirmed", "The original DAG refusal cannot be retained; no replacement was started.")
	}
	return s.finishReplay(ctx, job, dagReplayOutcome{Refusal: &typed})
}

func (s *Store) reconcileControlReplay(ctx context.Context, begin jobfiles.DAGReplayBegin, request []byte) (seam.DAGMutation, error) {
	jobs, err := s.jobs()
	if err != nil {
		return seam.DAGMutation{}, err
	}
	job, _, err := jobs.ReadRetained(begin.Record.RunID)
	if err != nil || job.Kind != kindDAG || job.ID != begin.Record.RunID {
		return seam.DAGMutation{}, held("control_unconfirmed", "The original DAG action is unconfirmed; no replacement was started.")
	}
	var run runDoc
	if json.Unmarshal(job.Body, &run) != nil {
		return seam.DAGMutation{}, held("control_unconfirmed", "The original DAG action evidence is unavailable; no replacement was started.")
	}
	m := run.ControlReplay[begin.Job.ID]
	if m == nil || string(run.RunID) != begin.Record.RunID || run.Principal != begin.Record.PrincipalID || m.IntentJobID != begin.Job.ID ||
		string(m.PrincipalID) != begin.Record.PrincipalID || string(m.CommandID) != begin.Record.CommandID || !bytes.Equal(m.Request, request) ||
		m.Result.SchemaVersion != seam.DAGMutationSchema || m.Result.CommandID != m.CommandID || m.Result.RunID != run.RunID || m.Result.ReceiptID == "" || m.Result.Revision <= 0 {
		return seam.DAGMutation{}, held("control_unconfirmed", "The original DAG action evidence does not match; no replacement was started.")
	}
	out := m.Result
	if !restoreMutationActor(&out, m.RecoveryActor) {
		return seam.DAGMutation{}, held("control_unconfirmed", "The original DAG caller evidence is unavailable; no replacement was started.")
	}
	if err = s.finishReplay(ctx, begin.Job, replayMutationOutcome(&out)); err != nil {
		return seam.DAGMutation{}, err
	}
	return out, nil
}
