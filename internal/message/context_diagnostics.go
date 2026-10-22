package message

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxSpanCounts struct{ trusted, nonoperator, unknown int }

func (a *Authority) logPreparedContext(job *dispatchJob, source, prepared seam.DispatchRequest, checkpoint *seam.ContextCheckpoint, stage string) {
	if a.log == nil || job == nil || job.op == nil {
		return
	}
	current, history := preparedInboxSpanCounts(source)
	policy := []byte(prepared.SourceTrustInstructions)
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
	if checkpoint == nil && nativeCheckpointID == "" && len(policy) == 0 && len(goalPolicy) == 0 &&
		current.trusted+current.nonoperator+current.unknown+history.trusted+history.nonoperator+history.unknown == 0 {
		return
	}
	inputBytes, inputDigest := preparedContextDigest(prepared)
	policyDigest := sha256.Sum256(policy)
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
		"source_policy_present", len(policy) > 0, "source_policy_bytes", len(policy),
		"source_policy_sha256", hex.EncodeToString(policyDigest[:]),
		"goal_id", goalID, "goal_revision", goalRevision,
		"goal_policy_present", len(goalPolicy) > 0, "goal_policy_bytes", len(goalPolicy),
		"goal_policy_sha256", hex.EncodeToString(goalDigest[:]),
		"current_trusted_source_spans", current.trusted,
		"current_nonoperator_source_spans", current.nonoperator,
		"current_unknown_source_spans", current.unknown,
		"history_trusted_source_spans", history.trusted,
		"history_nonoperator_source_spans", history.nonoperator,
		"history_unknown_source_spans", history.unknown,
		"projected_context_bytes", inputBytes, "projected_context_sha256", inputDigest)
}

func preparedInboxSpanCounts(req seam.DispatchRequest) (inboxSpanCounts, inboxSpanCounts) {
	var current, history inboxSpanCounts
	currentSeen, historySeen := map[seam.OpaqueID]bool{}, map[seam.OpaqueID]bool{}
	add := func(counts *inboxSpanCounts, seen map[seam.OpaqueID]bool, id seam.OpaqueID, origin string, editedBy seam.OpaqueID) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		switch {
		case origin == "operator" || editedBy != "":
			counts.trusted++
		case origin != "":
			counts.nonoperator++
		default:
			counts.unknown++
		}
	}
	for _, item := range req.Command.InboxBatch {
		add(&current, currentSeen, item.ItemID, item.Origin, item.EditedBy)
	}
	if req.WorkingTurns != nil {
		for _, turn := range req.WorkingTurns.Turns {
			for _, link := range turn.ControlLinks {
				add(&current, currentSeen, link.InboxItemID, link.InboxOrigin, link.InboxEditedBy)
			}
		}
	}
	for _, entry := range req.History.Entries {
		for _, item := range entry.InboxItems {
			add(&history, historySeen, item.ItemID, item.Origin, item.EditedBy)
		}
		if entry.WorkingTurns != nil {
			for _, turn := range entry.WorkingTurns.Turns {
				for _, link := range turn.ControlLinks {
					add(&history, historySeen, link.InboxItemID, link.InboxOrigin, link.InboxEditedBy)
				}
			}
		}
	}
	return current, history
}

type providerContextEntry struct {
	Input        seam.Content              `json:"input,omitempty"`
	Response     *seam.Content             `json:"response,omitempty"`
	WorkingTurns *seam.WorkingTurnSequence `json:"working_turns,omitempty"`
}

func preparedContextDigest(req seam.DispatchRequest) (int, string) {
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
