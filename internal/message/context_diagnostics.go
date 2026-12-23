package message

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) logPreparedContext(job *dispatchJob, source, prepared seam.DispatchRequest, checkpoint *seam.ContextCheckpoint, stage string) {
	if a.log == nil || job == nil || job.op == nil {
		return
	}
	goalPolicy := []byte(prepared.GoalInstructions)
	checkpointID := seam.OpaqueID("")
	coveredGeneration := 0
	if checkpoint != nil {
		checkpointID, coveredGeneration = checkpoint.ID, checkpoint.CoveredGeneration
	}
	nativeCheckpointID := seam.OpaqueID("")
	if prepared.Continuation != nil {
		nativeCheckpointID = prepared.Continuation.Decision.NativeContextCheckpointID
	}
	if checkpoint == nil && nativeCheckpointID == "" && len(goalPolicy) == 0 && lastGoalAppend(prepared.HostPromptAppends).Text == "" && len(job.op.relatedGoalContext) == 0 && len(prepared.HostGoalControlEvents) == 0 {
		return
	}
	inputBytes, inputDigest := preparedContextDigest(prepared)
	goalDigest := sha256.Sum256(goalPolicy)
	goalID, goalRevision := seam.OpaqueID(""), uint64(0)
	if job.op.goalExecution != nil {
		goalID, goalRevision = job.op.goalExecution.GoalID, job.op.goalExecution.GoalRevision
	}
	a.log.Info("message.provider_context_prepared", "module", "message",
		"operation_id", job.op.operationID, "trace_id", job.op.traceID,
		"conversation_id", job.cmd.ConversationID, "stage", stage,
		"projection_scope", "host_prepared_view_before_provider_codec",
		"host_checkpoint_id", checkpointID, "covered_generation", coveredGeneration,
		"native_checkpoint_id", nativeCheckpointID,
		"goal_id", goalID, "goal_revision", goalRevision,
		"goal_policy_location", goalPromptLocation(prepared),
		"goal_control_events_frozen", seam.SentGoalControlCount(prepared.HostPromptAppends),
		"related_goals_observed", len(job.op.relatedGoalContext), "related_goal_appended", lastRelatedGoal(prepared.HostPromptAppends) != "",
		"goal_policy_present", len(goalPolicy) > 0, "goal_policy_bytes", len(goalPolicy),
		"goal_policy_sha256", hex.EncodeToString(goalDigest[:]),
		"projected_context_bytes", inputBytes, "projected_context_sha256", inputDigest,
		"context_summary_bytes", len(prepared.ContextSummary))
}

type providerContextEntry struct {
	Input        seam.Content              `json:"input,omitempty"`
	Response     *seam.Content             `json:"response,omitempty"`
	WorkingTurns *seam.WorkingTurnSequence `json:"working_turns,omitempty"`
}

func preparedContextDigest(req seam.DispatchRequest) (int, string) {
	if req.Binding.ExecutionMode == seam.ExecutionModeOrdinary {
		req.History = req.History.WithRetainedSentKeyframes()
	}
	entries := make([]providerContextEntry, 0, len(req.History.Entries))
	for _, entry := range req.History.Entries {
		entries = append(entries, providerContextEntry{Input: entry.Input, Response: entry.Response, WorkingTurns: entry.WorkingTurns})
	}
	var standingInstructions string
	if req.AgentDefinition != nil {
		standingInstructions = provider.ComposeStandingAgentInstructions(req.AgentDefinition.EffectiveInstructions())
	}
	var currentInput seam.Content
	var currentWorkingTurns *seam.WorkingTurnSequence
	if req.WorkingTurns == nil {
		currentInput = req.CurrentPromptInput()
	} else {
		currentWorkingTurns = req.CurrentPromptWorkingTurns()
	}
	payload := struct {
		StandingInstructions string                    `json:"standing_instructions,omitempty"`
		HostInstructions     string                    `json:"host_instructions,omitempty"`
		Recovery             *seam.HarnessRecovery     `json:"recovery,omitempty"`
		History              []providerContextEntry    `json:"history,omitempty"`
		CurrentInput         seam.Content              `json:"current_input,omitempty"`
		CurrentWorkingTurns  *seam.WorkingTurnSequence `json:"current_working_turns,omitempty"`
	}{StandingInstructions: standingInstructions, HostInstructions: provider.HostContextInstructions(req), Recovery: req.History.Recovery, History: entries,
		CurrentInput: currentInput, CurrentWorkingTurns: currentWorkingTurns}
	digest := sha256.New()
	counted := &contextDigestWriter{Writer: digest}
	if err := json.NewEncoder(counted).Encode(payload); err != nil {
		return 0, ""
	}
	return counted.bytes, hex.EncodeToString(digest.Sum(nil))
}

type contextDigestWriter struct {
	io.Writer
	bytes int
}

func (w *contextDigestWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.bytes += n
	return n, err
}
