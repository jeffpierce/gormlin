package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Legacy history carries all turns. Paginated history qualifies its latest
// turn through the stable thread/turns/list newest-page query below.
type threadReadResult struct {
	Thread struct {
		ID          string `json:"id"`
		HistoryMode string `json:"historyMode"`
		Status      struct {
			Type string `json:"type"`
		} `json:"status"`
		Turns []struct {
			ID          string `json:"id"`
			Status      string `json:"status"`
			CompletedAt *int64 `json:"completedAt"`
		} `json:"turns"`
	} `json:"thread"`
}

func (a *Adapter) prepareSession(ctx context.Context, req seam.DispatchRequest, hostMCP *hostMCPOperation) (*seam.ProviderSession, *seam.TypedError, error) {
	session, _, failure, err := a.prepareSessionNoted(ctx, req, hostMCP)
	return session, failure, err
}

// prepareSessionNoted opens the turn's thread: it resumes the decided thread
// whatever its latest turn's state, and starts a new thread only when the
// decision says so or Codex refused the resume. A new thread for a
// conversation with history starts from Gormlin's prepared context; without it the
// dispatch answers seam.NativeThreadSeedFailure before any turn starts.
// refusal is Codex's own answer to a refused resume, for the record.
func (a *Adapter) prepareSessionNoted(ctx context.Context, req seam.DispatchRequest, hostMCP *hostMCPOperation) (*seam.ProviderSession, string, *seam.TypedError, error) {
	refusal := ""
	session, failure, err := a.openContinuedThread(ctx, req, hostMCP, &refusal)
	return session, refusal, failure, err
}

func (a *Adapter) openContinuedThread(ctx context.Context, req seam.DispatchRequest, hostMCP *hostMCPOperation, refusal *string) (*seam.ProviderSession, *seam.TypedError, error) {
	control := req.Continuation
	decision := control.Decision
	method := methodThreadStart
	_, err := hostToolSpecs(req.HostTools)
	if err != nil {
		return nil, nil, err
	}
	policy, err := threadPolicyFor(req.PermissionTier, req.WorkspaceRoot)
	if err != nil {
		return nil, nil, err
	}
	project, failure := projectThreadPolicyFor(req, a.transport, a.log)
	if failure != nil {
		return nil, failure, nil
	}
	open := func(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
		project.apply(params)
		raw, err := hostMCP.openThread(ctx, a.transport, method, params)
		if err == nil {
			if failure := project.qualify(ctx, method, raw); failure != nil {
				return nil, failure
			}
		}
		return raw, err
	}
	definitionInstructions := ""
	if req.AgentDefinition != nil {
		definitionInstructions = req.AgentDefinition.EffectiveInstructions()
	}
	standingState := control.StandingInstructions
	paramsFor := func(mode string) (map[string]any, seam.NativeStandingInstructionState, error) {
		instructions, state, composeErr := composeNativeStandingInstructions(definitionInstructions, control.StandingInstructions)
		if composeErr != nil {
			return nil, state, composeErr
		}
		instructions = composeNativeHostToolInstructions(instructions, req.HostTools)
		if host := provider.HostContextInstructions(req); host != "" {
			instructions += "\n\n" + host
		}
		if own := project.projectInstructions(); own != "" {
			instructions += "\n\n" + own
		}
		params := map[string]any{"model": req.Binding.VendorModelID, "developerInstructions": instructions,
			"approvalPolicy": policy.approval, "sandbox": policy.sandbox}
		if req.WorkspaceRoot != "" {
			params["cwd"] = req.WorkspaceRoot
		}
		return params, state, nil
	}
	params, standingState, err := paramsFor(decision.Mode)
	if err != nil {
		return nil, standingInstructionValidationFailure(), nil
	}
	developerInstructions := params["developerInstructions"].(string)
	if decision.Mode == seam.ContinuationImport && seam.NeedsNativeThreadSeed(req) {
		return nil, seam.NativeThreadSeedFailure(decision.Reason), nil
	}
	var session *seam.ProviderSession
	if decision.Mode == seam.ContinuationResume {
		if decision.Session == nil {
			return nil, nil, fmt.Errorf("codex: resume decision has no session")
		}
		prior := *decision.Session
		session = &prior
		stateCopy := standingState
		session.StandingInstructions = &stateCopy
		raw, err := a.transport.Do(ctx, "thread/read", map[string]any{"threadId": session.ProviderSessionID, "includeTurns": false})
		remote := a.inspectTip(ctx, raw, false)
		if err != nil {
			remote.Failure = "thread_read_failed"
		}
		effective, failure := control.Authorize(ctx, remote)
		if failure != nil {
			return session, failure, nil
		}
		control.Decision = effective
		decision = effective
		if decision.Mode == seam.ContinuationResume {
			params, standingState, err = paramsFor(decision.Mode)
			if err != nil {
				return nil, standingInstructionValidationFailure(), nil
			}
			developerInstructions = params["developerInstructions"].(string)
			params["threadId"] = session.ProviderSessionID
			method = methodThreadResume
			if remote.HistoryMode == "paginated" {
				// Resume hydrates the full history unless told not to, which Codex
				// deprecates for paginated threads; their tip is paged instead.
				params["excludeTurns"] = true
			}
		} else {
			if seam.NeedsNativeThreadSeed(req) {
				a.log.Info("codex: earlier thread not continued; new thread waits for Gormlin's prepared context", "reason", decision.Reason,
					"thread_id", session.ProviderSessionID, "effect", "no turn started; the request is prepared again as the new thread's starting context")
				return nil, seam.NativeThreadSeedFailure(decision.Reason), nil
			}
			session = nil
			params, standingState, err = paramsFor(decision.Mode)
			if err != nil {
				return nil, standingInstructionValidationFailure(), nil
			}
			developerInstructions = params["developerInstructions"].(string)
			a.log.Info("codex: earlier thread not continued; starting a new thread", "reason", decision.Reason,
				"source_head", decision.SourceHead, "source_generation", decision.SourceGeneration)
		}
	}
	if method == methodThreadResume {
		// Installed ThreadResumeParams has no dynamicTools field. Existing
		// provider declarations stay provider-owned; this dispatch's scoped MCP
		// config and HostTools snapshot remain its current executor authority.
		delete(params, "dynamicTools")
	}
	raw, err := open(ctx, method, params)
	if err != nil {
		var failure *seam.TypedError
		if errors.As(err, &failure) && failure.UnderlyingCause.Source == "provider.codex.project_read" {
			return session, failure, nil
		}
		if method == methodThreadResume {
			answer, answered := codexResumeRefusal(err)
			if !answered {
				// Not Codex refusing (a lost reply, a closed process, a host
				// failure): the turn fails and the next one resumes again.
				return session, nil, fmt.Errorf("codex: %s failed: %w", method, err)
			}
			effective, failure := control.Authorize(ctx, seam.RemoteContinuation{Failure: "thread_resume_failed"})
			if failure != nil {
				return session, failure, nil
			}
			if effective.Mode == seam.ContinuationResume {
				return session, continuationObservationFailure("thread_resume_failed"), nil
			}
			refused := session.ProviderSessionID
			control.Decision, decision, session = effective, effective, nil
			*refusal = answer
			if seam.NeedsNativeThreadSeed(req) {
				a.log.Warn("codex: Codex refused to resume the thread; new thread waits for Gormlin's prepared context", "conversation_id", req.Command.ConversationID,
					"thread_id", refused, "codex_error", answer, "reason", decision.Reason,
					"effect", "no turn started; the request is prepared again as the new thread's starting context")
				return nil, seam.NativeThreadSeedFailure(decision.Reason), nil
			}
			params, standingState, err = paramsFor(decision.Mode)
			if err != nil {
				return nil, standingInstructionValidationFailure(), nil
			}
			a.log.Warn("codex: Codex refused to resume the thread; starting a new thread", "conversation_id", req.Command.ConversationID,
				"thread_id", refused, "codex_error", answer, "reason", decision.Reason,
				"effect", "the earlier Codex thread and its compaction are not continued")
			raw, err = open(ctx, methodThreadStart, params)
			if err != nil {
				return nil, nil, fmt.Errorf("codex: thread/start after continuation import failed: %w", err)
			}
			method = methodThreadStart
		} else {
			return session, nil, fmt.Errorf("codex: %s failed: %w", method, err)
		}
	}
	var result threadReadResult
	if json.Unmarshal(raw, &result) != nil || result.Thread.ID == "" {
		return session, nil, fmt.Errorf("codex: %s returned no thread ID", method)
	}
	if session != nil && result.Thread.ID != session.ProviderSessionID {
		effective, failure := control.Authorize(ctx, seam.RemoteContinuation{Failure: "resume_thread_identity_changed"})
		if failure != nil {
			return session, failure, nil
		}
		if effective.Mode == seam.ContinuationResume {
			return session, continuationObservationFailure("resume_thread_identity_changed"), nil
		}
		control.Decision, decision, session = effective, effective, nil
		if seam.NeedsNativeThreadSeed(req) {
			a.log.Warn("codex: resume answered for another thread; new thread waits for Gormlin's prepared context", "conversation_id", req.Command.ConversationID,
				"reason", decision.Reason, "answered_thread_id", result.Thread.ID, "effect", "no turn started; the request is prepared again as the new thread's starting context")
			return nil, seam.NativeThreadSeedFailure(decision.Reason), nil
		}
		params, standingState, err = paramsFor(decision.Mode)
		if err != nil {
			return nil, standingInstructionValidationFailure(), nil
		}
		raw, err = open(ctx, methodThreadStart, params)
		if err != nil {
			return nil, nil, fmt.Errorf("codex: thread/start after continuation import failed: %w", err)
		}
		if json.Unmarshal(raw, &result) != nil || result.Thread.ID == "" {
			return nil, nil, fmt.Errorf("codex: thread/start after continuation import returned no thread ID")
		}
		*refusal = "resume answered for another thread"
		a.log.Warn("codex: resume answered for another thread; started a new thread", "conversation_id", req.Command.ConversationID,
			"reason", decision.Reason, "thread_id", result.Thread.ID)
	}
	// A resumed thread is continued whatever its latest turn's state: Codex
	// keeps a stopped, failed or interrupted turn in the thread and the next
	// turn continues after it, so the tip is not read again here.
	if session != nil {
		if failure, err := a.applyThreadSettings(ctx, req, session.ProviderSessionID, developerInstructions, definitionInstructions); failure != nil || err != nil {
			return session, failure, err
		}
	}
	stateCopy := standingState
	return &seam.ProviderSession{ProviderSessionID: result.Thread.ID, StandingInstructions: &stateCopy}, nil, nil
}

// Only events identifying this exact thread and turn may mutate its stream.
func belongsToTurn(msg InboundMessage, session *seam.ProviderSession) bool {
	var identity struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Turn     struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(msg.Params, &identity) != nil {
		return false
	}
	if identity.TurnID == "" {
		identity.TurnID = identity.Turn.ID
	}
	return identity.ThreadID == session.ProviderSessionID && identity.TurnID == session.ProviderTurnID
}

// Completeness here means a qualified latest-tip observation, not that every
// historical page was loaded. nextCursor refers only to older turns after this
// descending page and cannot conceal a newer tip. No timestamp/ID sorting is
// substituted for the provider's explicit stable pagination order.
func localMethodRefusal(err error) (seam.TypedError, bool) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Source == "provider.codex.auth" && typed.UnderlyingCause.Type == "method_refused" {
			return typed, true
		}
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.UnderlyingCause.Source == "provider.codex.auth" && pointer.UnderlyingCause.Type == "method_refused" {
		return *pointer, true
	}
	return seam.TypedError{}, false
}
