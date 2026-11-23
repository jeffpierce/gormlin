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

// findOrBeginReplay is the command-id dedupe for create and retry: one keyed
// read of the retained record this command id names, and if there is none, one
// write of the intent. It never scans the retained jobs. If the history cannot
// be read or written (an unreadable job file, an unconfirmed write) the command
// fails OPEN: it runs with no record (begin.Job.ID is empty and finishReplay
// does nothing), and the WARN "DAG command history unavailable; running without
// dedupe" says why. A command id reused for a different request is the one
// refusal kept: that is a real duplicate-or-conflict, not a storage fault.
func (s *Store) findOrBeginReplay(ctx context.Context, req jobfiles.DAGReplayRequest) (jobfiles.DAGReplayBegin, error) {
	var begin jobfiles.DAGReplayBegin
	jobs, err := s.jobs()
	if err != nil {
		return begin, err
	}
	begin, err = s.findOrBeginReplayKeyed(ctx, jobs, req)
	switch {
	case err == nil:
		return begin, nil
	case errors.Is(err, jobfiles.ErrDAGReplayConflict):
		return jobfiles.DAGReplayBegin{}, s.replayStorageError(err, replayIdentOfRequest(req, "find"))
	case ctx.Err() != nil:
		return jobfiles.DAGReplayBegin{}, ctx.Err()
	}
	c := classifyReplayError(err)
	s.replayLog().Warn("DAG command history unavailable; running without dedupe", "module", "dag", "command_id", req.CommandID, "run_id", req.RunID, "operation", req.Operation,
		"cause", c.typ, "detail", boundedDetail(err), "effect", "the command runs once now; a repeat of this exact command id is not recognised")
	return jobfiles.DAGReplayBegin{Created: true, Record: jobfiles.DAGReplayRecord{RunID: req.RunID, Operation: req.Operation}}, nil
}

func (s *Store) findOrBeginReplayKeyed(ctx context.Context, jobs *jobfiles.Store, req jobfiles.DAGReplayRequest) (jobfiles.DAGReplayBegin, error) {
	var begin jobfiles.DAGReplayBegin
	job, record, found, err := jobs.FindDAGReplay(ctx, req)
	if errors.Is(err, jobfiles.ErrWriteUnconfirmed) {
		// Only the exact original attempted command envelope may be resolved.
		if jobs.ReconcileDAGReplayWrite(ctx, req) == nil {
			job, record, found, err = jobs.FindDAGReplay(ctx, req)
		}
	}
	if err != nil {
		return begin, err
	}
	if found {
		if record.Phase == "not_started" {
			var claim jobfiles.DAGReplayCompletion
			if err := jobs.ClaimDAGReplayUnstarted(ctx, job, &claim); err != nil || !claim.Committed {
				return begin, errors.Join(err, jobfiles.ErrDAGReplayUnconfirmed)
			}
			var claimed jobfiles.DAGReplayRecord
			if json.Unmarshal(claim.Attempted.Body, &claimed) != nil || claimed.Phase != "intent" {
				return begin, jobfiles.ErrDAGReplayUnconfirmed
			}
			begin.Job, begin.Record, begin.Created = claim.Attempted, claimed, true
			return begin, nil
		}
		begin.Job, begin.Record = job, record
		return begin, nil
	}
	if err = jobs.BeginDAGReplay(ctx, req, &begin); err != nil {
		return begin, err
	}
	// Another caller may have completed a no-effect release between the read
	// and Begin. Claim its exact retained generation before any effect.
	if !begin.Created && begin.Record.Phase == "not_started" {
		var claim jobfiles.DAGReplayCompletion
		if err := jobs.ClaimDAGReplayUnstarted(ctx, begin.Job, &claim); err != nil || !claim.Committed {
			return begin, errors.Join(err, jobfiles.ErrDAGReplayUnconfirmed)
		}
		if json.Unmarshal(claim.Attempted.Body, &begin.Record) != nil || begin.Record.Phase != "intent" {
			return begin, jobfiles.ErrDAGReplayUnconfirmed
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
	if intent.ID == "" {
		return nil // no record was kept for this command (findOrBeginReplay failed open)
	}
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
