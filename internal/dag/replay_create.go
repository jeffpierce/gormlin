package dag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) createDAGReplay(ctx context.Context, cmd seam.DAGCreateCommand) (seam.DAGMutation, error) {
	if !boundedDAGText(string(cmd.Endpoint.PrincipalID), 512) || cmd.Endpoint.PrincipalID == "" || !boundedDAGText(string(cmd.CommandID), 512) || cmd.CommandID == "" {
		return seam.DAGMutation{}, invalid("replay_identity", "The original DAG caller and command are required.")
	}
	if s.conversations == nil {
		return seam.DAGMutation{}, held("replay_caller_unavailable", "The DAG caller cannot be qualified.")
	}
	if err := s.conversations.ValidateDAGReplayEndpoint(ctx, cmd.Endpoint); err != nil {
		return seam.DAGMutation{}, err
	}
	if cmd.Agent != nil {
		if err := s.conversations.ValidateDAGReplayActor(ctx, cmd.Agent.Actor, cmd.Endpoint); err != nil {
			return seam.DAGMutation{}, err
		}
	}
	request, err := canonicalDAGCreateRequest(cmd)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	runID := seam.NewOpaqueID()
	req := jobfiles.DAGReplayRequest{PrincipalID: string(cmd.Endpoint.PrincipalID), CommandID: string(cmd.CommandID), Operation: "create", RunID: string(runID), CanonicalRequest: request}
	begin, err := s.findOrBeginReplay(ctx, req)
	if err != nil {
		return seam.DAGMutation{}, err
	}
	if !begin.Created {
		if begin.Record.Phase == "intent" {
			return s.reconcileCreateReplay(ctx, begin, request)
		}
		return decodeReplayOutcome(begin.Record)
	}
	// Pure validation occurs after the intent is durably reserved and before
	// workspace, child, or run effects. Its exact typed refusal can be saved.
	if validation := validateCreate(cmd); validation != nil {
		if typed, ok := validation.(seam.TypedError); ok {
			if err := s.finishReplay(ctx, begin.Job, dagReplayOutcome{Refusal: &typed}); err != nil {
				return seam.DAGMutation{}, err
			}
		}
		return seam.DAGMutation{}, validation
	}
	marker := &runCreateReplayMarker{IntentJobID: begin.Job.ID, PrincipalID: cmd.Endpoint.PrincipalID,
		CommandID: cmd.CommandID, Request: bytes.Clone(request), Result: seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema,
			CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: seam.OpaqueID(begin.Record.RunID), Disposition: "created"}}
	var out seam.DAGMutation
	if begin.Job.ID == "" {
		marker = nil // no record was kept for this command (findOrBeginReplay failed open)
	}
	for attempt := 0; attempt < 4; attempt++ {
		out, err = s.createDAGCurrent(ctx, cmd, marker)
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != seam.CodeConfigStale {
			break
		}
		s.log.Info("DAG create rebasing after concurrent configuration change", "module", "dag", "command_id", cmd.CommandID, "attempt", attempt+1)
	}
	if err != nil {
		// An effect may already have occurred. Leave the original intent for
		// qualified reconciliation; do not repeat the create on an exact retry.
		return seam.DAGMutation{}, err
	}
	if err = s.finishReplay(ctx, begin.Job, replayMutationOutcome(&out)); err != nil {
		return seam.DAGMutation{}, err
	}
	return out, nil
}

func (s *Store) reconcileCreateReplay(ctx context.Context, begin jobfiles.DAGReplayBegin, request []byte) (seam.DAGMutation, error) {
	jobs, err := s.jobs()
	if err != nil {
		return seam.DAGMutation{}, err
	}
	job, _, err := jobs.ReadRetained(begin.Record.RunID)
	if err != nil || job.Kind != kindDAG || job.ID != begin.Record.RunID {
		return seam.DAGMutation{}, held("create_unconfirmed", "The original DAG creation is unconfirmed; no replacement was started.")
	}
	var run runDoc
	if err := json.Unmarshal(job.Body, &run); err != nil || run.CreateReplay == nil {
		return seam.DAGMutation{}, held("create_unconfirmed", "The original DAG creation evidence is unavailable; no replacement was started.")
	}
	m := run.CreateReplay
	if string(run.RunID) != begin.Record.RunID || run.Principal != begin.Record.PrincipalID || m.IntentJobID != begin.Job.ID ||
		string(m.PrincipalID) != begin.Record.PrincipalID || string(m.CommandID) != begin.Record.CommandID || !bytes.Equal(m.Request, request) ||
		m.Result.SchemaVersion != seam.DAGMutationSchema || m.Result.CommandID != m.CommandID || m.Result.RunID != run.RunID || m.Result.ReceiptID == "" || m.Result.Disposition != "created" || m.Result.Revision <= 0 {
		return seam.DAGMutation{}, held("create_unconfirmed", "The original DAG creation evidence does not match; no replacement was started.")
	}
	out := m.Result
	if err = s.finishReplay(ctx, begin.Job, replayMutationOutcome(&out)); err != nil {
		return seam.DAGMutation{}, err
	}
	return out, nil
}
