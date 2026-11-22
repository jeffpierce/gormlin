package dag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type dagReplayOutcome struct {
	Mutation      *seam.DAGMutation `json:"mutation,omitempty"`
	Refusal       *seam.TypedError  `json:"refusal,omitempty"`
	RecoveryActor *replayActor      `json:"recovery_actor,omitempty"`
}

func mutationRecoveryActor(m seam.DAGMutation) *replayActor {
	if m.NativeAbandonRetry == nil || m.NativeAbandonRetry.Recovery == nil {
		return nil
	}
	actor := replayActorOf(m.NativeAbandonRetry.Recovery.Actor)
	return &actor
}

func restoreMutationActor(m *seam.DAGMutation, saved *replayActor) bool {
	if m.NativeAbandonRetry == nil || m.NativeAbandonRetry.Recovery == nil {
		return saved == nil
	}
	if saved == nil {
		return false
	}
	actor := saved.Actor
	actor.Origin.Endpoint = saved.OriginEndpoint
	if saved.DAG != nil {
		worker := saved.DAG.Worker
		worker.Origin.Endpoint = saved.DAG.OriginEndpoint
		actor.DAG = &worker
	}
	m.NativeAbandonRetry.Recovery.Actor = actor
	return true
}

func replayMutationOutcome(m *seam.DAGMutation) dagReplayOutcome {
	return dagReplayOutcome{Mutation: m, RecoveryActor: mutationRecoveryActor(*m)}
}

// replayScanAttempts bounds how often the history scan is repeated when another
// run writes job files mid-scan (jobfiles.ErrRetainedChanged). Such a race says
// nothing about the history itself; BeginDAGReplay already retries it this way.
const replayScanAttempts = 4

func (s *Store) findReplayStable(ctx context.Context, jobs *jobfiles.Store, req jobfiles.DAGReplayRequest) (job jobfiles.Job, record jobfiles.DAGReplayRecord, found bool, err error) {
	for attempt := 1; attempt <= replayScanAttempts; attempt++ {
		job, record, found, err = jobs.FindDAGReplay(ctx, req)
		if errors.Is(err, jobfiles.ErrWriteUnconfirmed) {
			// Only the exact original attempted command envelope may be
			// resolved. A marker for another command remains a hold.
			if jobs.ReconcileDAGReplayWrite(ctx, req) == nil {
				job, record, found, err = jobs.FindDAGReplay(ctx, req)
			}
		}
		if !errors.Is(err, jobfiles.ErrRetainedChanged) || ctx.Err() != nil {
			return
		}
		s.replayLog().Debug("DAG action history scan raced a job-file write; rescanning", "module", "dag", "command_id", req.CommandID, "run_id", req.RunID, "operation", req.Operation, "attempt", attempt, "of", replayScanAttempts)
	}
	return
}

// findOrBeginReplay first resolves a prior identity without reading mutable
// configuration. A newly absent identity is rescanned and reserved by Jobs
// under its stamp after reading the current limits.
func (s *Store) findOrBeginReplay(ctx context.Context, req jobfiles.DAGReplayRequest) (jobfiles.DAGReplayBegin, error) {
	var begin jobfiles.DAGReplayBegin
	jobs, err := s.jobs()
	if err != nil {
		return begin, err
	}
	job, record, found, err := s.findReplayStable(ctx, jobs, req)
	if err != nil {
		return begin, s.replayStorageError(err, replayIdentOfRequest(req, "find"))
	}
	if found {
		if record.Phase == "not_started" {
			var claim jobfiles.DAGReplayCompletion
			if err := jobs.ClaimDAGReplayUnstarted(ctx, job, &claim); err != nil || !claim.Committed {
				return begin, s.replayStorageError(err, replayIdentOfRequest(req, "claim_unstarted"))
			}
			var claimed jobfiles.DAGReplayRecord
			if json.Unmarshal(claim.Attempted.Body, &claimed) != nil || claimed.Phase != "intent" {
				return begin, held("replay_unconfirmed", "The original DAG action reservation is unavailable.")
			}
			begin.Job, begin.Record, begin.Created = claim.Attempted, claimed, true
			return begin, nil
		}
		begin.Job, begin.Record = job, record
		return begin, nil
	}
	if s.configuration == nil {
		return begin, held("replay_limits_unavailable", "DAG action history limits are unavailable; no action was started.")
	}
	snap, err := s.configuration.Read(ctx)
	if err != nil {
		return begin, err
	}
	limits := jobfiles.DAGReplayLimits{TotalBytes: snap.Config.DAGReplayTotalBytes, MaxRecords: snap.Config.DAGReplayMaxRecords, PerRunBytes: snap.Config.DAGReplayPerRunBytes}
	if err = jobs.BeginDAGReplay(ctx, req, limits, &begin); err != nil {
		return begin, s.replayStorageError(err, replayIdentOfRequest(req, "begin"))
	}
	// Another caller may have completed a no-effect release between the first
	// scan and Begin. Claim its exact retained generation before any effect.
	if !begin.Created && begin.Record.Phase == "not_started" {
		var claim jobfiles.DAGReplayCompletion
		if err := jobs.ClaimDAGReplayUnstarted(ctx, begin.Job, &claim); err != nil || !claim.Committed {
			return begin, s.replayStorageError(err, replayIdentOfRequest(req, "claim_after_begin"))
		}
		if json.Unmarshal(claim.Attempted.Body, &begin.Record) != nil || begin.Record.Phase != "intent" {
			return begin, held("replay_unconfirmed", "The original DAG action reservation is unavailable.")
		}
		begin.Job, begin.Created = claim.Attempted, true
	}
	return begin, nil
}

func decodeReplayOutcome(record jobfiles.DAGReplayRecord) (seam.DAGMutation, error) {
	var out dagReplayOutcome
	dec := json.NewDecoder(bytes.NewReader(record.CanonicalResult))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || (out.Mutation == nil) == (out.Refusal == nil) {
		return seam.DAGMutation{}, held("replay_result_unconfirmed", "The original DAG action result is unavailable.")
	}
	if record.Phase == "refusal" && out.Refusal != nil {
		return seam.DAGMutation{}, *out.Refusal
	}
	if record.Phase == "result" && out.Mutation != nil && string(out.Mutation.CommandID) == record.CommandID &&
		string(out.Mutation.RunID) == record.RunID && restoreMutationActor(out.Mutation, out.RecoveryActor) {
		return *out.Mutation, nil
	}
	return seam.DAGMutation{}, held("replay_result_unconfirmed", "The original DAG action result does not match its command.")
}

// finishReplay writes a bounded result only after the actual action returns.
// A failed or uncertain result write is never permission to repeat the action.
func (s *Store) finishReplay(ctx context.Context, intent jobfiles.Job, outcome dagReplayOutcome) error {
	raw, err := json.Marshal(outcome)
	if err != nil || len(raw) > 16<<10 {
		return held("replay_result_unconfirmed", "The original DAG result could not be retained; do not repeat the action.")
	}
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	var completion jobfiles.DAGReplayCompletion
	if err = jobs.CompleteDAGReplay(ctx, intent, jobfiles.DAGReplayResult{CanonicalResult: raw, Refused: outcome.Refusal != nil}, &completion); err != nil {
		return s.replayStorageError(err, replayIdentOfJob(intent, "complete_result_write"))
	}
	return nil
}
