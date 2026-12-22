package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A cold app-server can read a stored rollout without loading it. Resume the
// exact already-qualified source before compact, then re-read its tip so no
// earlier authorization is reused after a concurrent remote change.
func qualifyColdCompactionSession(ctx context.Context, req seam.DispatchRequest, source seam.ProviderSession,
	process managedEndpoint, log *slog.Logger) (seam.ContinuationDecision, bool, error) {
	adapter := &Adapter{transport: managedCompactionReader{process: process}}
	decision := req.Continuation.Decision
	params, instructions, standingState, err := compactionResumeParams(req, decision)
	if err != nil {
		return decision, false, err
	}
	project, failure := projectThreadPolicyFor(req, adapter.transport, log)
	if failure != nil {
		return decision, false, failure
	}
	project.apply(params)
	params["threadId"] = source.ProviderSessionID
	// Only the thread's identity is read from the reply. Without this the
	// resume returns the thread's whole history in one frame, which Codex
	// deprecates and which a long conversation makes larger than a frame may be.
	params["excludeTurns"] = true
	var raw json.RawMessage
	err = process.Do(ctx, appserver.MethodThreadResume, params, &raw)
	if err != nil {
		return reauthorizeCompactionFallback(ctx, req, decision, "thread_resume_failed")
	}
	if failure := project.qualify(ctx, appserver.MethodThreadResume+" (host compaction)", raw); failure != nil {
		return decision, false, failure
	}
	var resumed struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &resumed) != nil || resumed.Thread.ID != source.ProviderSessionID {
		return reauthorizeCompactionFallback(ctx, req, decision, "resume_thread_identity_changed")
	}
	decision, ready, err := requalifyCompactionTip(ctx, req, adapter, decision, source)
	if err != nil || !ready {
		return decision, ready, err
	}
	decision = withCompactionStandingState(decision, standingState)
	err = process.Do(ctx, appserver.MethodThreadSettingsUpdate, map[string]any{
		"threadId": source.ProviderSessionID,
		"collaborationMode": map[string]any{"mode": "default", "settings": map[string]any{
			"model": req.Binding.VendorModelID, "developer_instructions": instructions,
		}},
	}, nil)
	if err != nil {
		return decision, false, fmt.Errorf("codex: compaction source settings update failed: %w", err)
	}
	decision, ready, err = requalifyCompactionTip(ctx, req, adapter, decision, source)
	if err != nil || !ready {
		return decision, ready, err
	}
	return withCompactionStandingState(decision, standingState), true, nil
}

func compactionResumeParams(req seam.DispatchRequest, decision seam.ContinuationDecision) (map[string]any, string, seam.NativeStandingInstructionState, error) {
	policy, err := threadPolicyFor(req.PermissionTier, req.WorkspaceRoot)
	if err != nil {
		return nil, "", seam.NativeStandingInstructionState{}, err
	}
	definition := ""
	if req.AgentDefinition != nil {
		definition = req.AgentDefinition.EffectiveInstructions()
	}
	instructions, state, err := composeNativeStandingInstructions(definition, req.Continuation.StandingInstructions)
	if err != nil {
		return nil, "", state, err
	}
	if host := provider.HostContextInstructions(req); host != "" {
		instructions += "\n\n" + host
	}
	// ThreadResumeParams intentionally has no dynamicTools field on the
	// installed app-server. Resuming preserves stored declarations; req.HostTools
	// remains available for per-dispatch authorization and execution.
	params := map[string]any{"model": req.Binding.VendorModelID,
		"developerInstructions": instructions, "approvalPolicy": policy.approval, "sandbox": policy.sandbox}
	if req.WorkspaceRoot != "" {
		params["cwd"] = req.WorkspaceRoot
	}
	// This resume may be what loads the thread into the app-server, and a
	// loaded thread keeps the config it was loaded with: carry the threshold.
	if config := threadCompactionFor(req.ContextBudget).apply(nil); config != nil {
		params["config"] = config
	}
	return params, instructions, state, nil
}

func withCompactionStandingState(decision seam.ContinuationDecision, state seam.NativeStandingInstructionState) seam.ContinuationDecision {
	if decision.Session == nil {
		return decision
	}
	session := cloneObservedSession(*decision.Session, decision.Session.ProviderTurnID)
	session.StandingInstructions = &state
	decision.Session = &session
	return decision
}

func requalifyCompactionTip(ctx context.Context, req seam.DispatchRequest, adapter *Adapter,
	prior seam.ContinuationDecision, source seam.ProviderSession) (seam.ContinuationDecision, bool, error) {
	raw, err := adapter.transport.Do(ctx, appserver.MethodThreadRead,
		map[string]any{"threadId": source.ProviderSessionID, "includeTurns": false})
	remote := adapter.inspectTip(ctx, raw, false)
	if err != nil {
		remote.Failure = "thread_read_failed"
	}
	effective, failure := req.Continuation.Authorize(ctx, remote)
	if failure != nil {
		return prior, false, failure
	}
	return validateCompactionRequalification(effective, prior, source)
}

func reauthorizeCompactionFallback(ctx context.Context, req seam.DispatchRequest,
	prior seam.ContinuationDecision, reason string) (seam.ContinuationDecision, bool, error) {
	effective, failure := req.Continuation.Authorize(ctx, seam.RemoteContinuation{Failure: reason})
	if failure != nil {
		return prior, false, failure
	}
	return validateCompactionRequalification(effective, prior, seam.ProviderSession{})
}

func validateCompactionRequalification(effective, prior seam.ContinuationDecision,
	source seam.ProviderSession) (seam.ContinuationDecision, bool, error) {
	if effective.NativeHome != prior.NativeHome || effective.SourceHead != prior.SourceHead ||
		effective.SourceGeneration != prior.SourceGeneration {
		return prior, false, managedFailure("context_compaction_requalification_source_changed")
	}
	switch effective.Mode {
	case seam.ContinuationImport, seam.ContinuationEmpty:
		if effective.Session != nil || effective.NativeContextCheckpointID != "" {
			return prior, false, managedFailure("context_import_retained_stale_session")
		}
		return effective, false, nil
	case seam.ContinuationResume:
		if effective.Session == nil || source.ProviderSessionID == "" || source.ProviderTurnID == "" ||
			effective.Session.ProviderSessionID != source.ProviderSessionID || effective.Session.ProviderTurnID != source.ProviderTurnID ||
			effective.NativeContextCheckpointID != prior.NativeContextCheckpointID {
			return prior, false, continuationObservationFailure("compaction_source_tip_changed")
		}
		return effective, true, nil
	default:
		return prior, false, managedFailure("context_compaction_decision_unqualified")
	}
}
