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
// be read or written, Retry returns the storage cause before admission. Create
// keeps its existing fail-open behavior.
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
		return jobfiles.DAGReplayBegin{}, s.replayConflictError(err, replayIdentOfRequest(req, "find"))
	case ctx.Err() != nil:
		return jobfiles.DAGReplayBegin{}, ctx.Err()
	case errors.Is(err, jobfiles.ErrFinalizationBusy):
		s.replayLog().Info("DAG command record busy", "module", "dag", "receipt", true, "command_id", req.CommandID, "run_id", req.RunID,
			"operation", req.Operation, "cause", "replay_command_busy", "detail", boundedDetail(err))
		return jobfiles.DAGReplayBegin{}, errors.Join(held("replay_command_busy", "This command's saved record is still being written. Retry with the same command ID."), err)
	}
	c := classifyReplayError(err)
	if req.Operation == string(seam.DAGActionRetry) || req.Operation == string(seam.DAGActionRetryAt) || req.Operation == string(seam.DAGActionTaskNote) {
		s.replayLog().Warn("DAG retry replay unavailable", "module", "dag", "command_id", req.CommandID, "run_id", req.RunID, "operation", req.Operation,
			"cause", c.typ, "detail", boundedDetail(err), "effect", "no new attempt admitted")
		return jobfiles.DAGReplayBegin{}, errors.Join(held(c.typ, "Retry could not confirm its saved command record. Retry with the same command ID after storage is available."), err)
	}
	s.replayLog().Warn("DAG command history unavailable; running without dedupe", "module", "dag", "command_id", req.CommandID, "run_id", req.RunID, "operation", req.Operation,
		"cause", c.typ, "detail", boundedDetail(err), "effect", "the command runs once now; a repeat of this exact command id is not recognised")
	return jobfiles.DAGReplayBegin{Created: true, Record: jobfiles.DAGReplayRecord{RunID: req.RunID, Operation: req.Operation}}, nil
}

func (s *Store) findOrBeginReplayKeyed(ctx context.Context, jobs *jobfiles.Store, req jobfiles.DAGReplayRequest) (jobfiles.DAGReplayBegin, error) {
	var begin jobfiles.DAGReplayBegin
	job, record, found, err := jobs.FindDAGReplay(ctx, req)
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
		return seam.DAGMutation{}, held("replay_result_unreadable", "This command id already ran, but its saved result cannot be read. It is not run again; send a new command id if you need it done again.")
	}
	if record.Phase == "refusal" && out.Refusal != nil {
		return seam.DAGMutation{}, *out.Refusal
	}
	if record.Phase == "result" && out.Mutation != nil && string(out.Mutation.CommandID) == record.CommandID &&
		string(out.Mutation.RunID) == record.RunID && restoreMutationActor(out.Mutation, out.RecoveryActor) {
		return *out.Mutation, nil
	}
	return seam.DAGMutation{}, held("replay_result_unreadable", "This command id already ran, but its saved result does not match the command. It is not run again; send a new command id if you need it done again.")
}

// finishReplay saves a bounded result after the action returned. The action
// has already happened, so a result that cannot be saved is a WARN, never an
// error to the caller: the caller gets the real outcome, and a repeat of the
// command id is answered from the run's own saved record (reconcileCreateReplay,
// reconcileControlReplay) or is not run again.
func (s *Store) finishReplay(ctx context.Context, intent jobfiles.Job, outcome dagReplayOutcome) {
	if intent.ID == "" {
		return // no record was kept for this command (findOrBeginReplay failed open)
	}
	id := replayIdentOfJob(intent, "complete_result_write")
	raw, err := json.Marshal(outcome)
	if err == nil && len(raw) > 16<<10 {
		err = errors.New("result is larger than the 16 KB the command record keeps")
	}
	if err == nil {
		var jobs *jobfiles.Store
		if jobs, err = s.jobs(); err == nil {
			var completion jobfiles.DAGReplayCompletion
			err = jobs.CompleteDAGReplay(ctx, intent, jobfiles.DAGReplayResult{CanonicalResult: raw, Refused: outcome.Refusal != nil}, &completion)
		}
	}
	if err != nil {
		s.replayLog().Warn("DAG command result not saved", "module", "dag", "command_id", id.CommandID, "run_id", id.RunID, "operation", id.Operation,
			"cause", boundedDetail(err), "effect", "the caller still gets the outcome; the command was done and is not run again")
	}
}
