package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// One joined worker owns cancellation, shadow retry and effect-release work.
// No recovery path below ever calls RespondPagePermissionCurrent.
type pagePermissionRecoveryHost interface {
	PagePermissionEffectsRetired() bool
	CancelPagePermission(uint64, cef.PagePermissionProfile) (cef.PagePermissionAnswerObservation, error)
	ReconcilePagePermissionEffect(uint64, cef.PagePermissionProfile, func() (cef.PagePermissionStamp, error)) (int, error)
	ReleasePagePermissionEffect(uint64, cef.PagePermissionProfile) error
}

func (b *browserWiring) reconcilePagePermissionOperations(host pagePermissionRecoveryHost) bool {
	if host.PagePermissionEffectsRetired() {
		b.pageAccess.operationMu.Lock()
		for id, op := range b.pageAccess.operations {
			if op.releaseWanted || op.effectRetired || op.callback != cef.PagePermissionCallbackHeld {
				cause := "callback_outcome_unknown"
				if op.effectRetired {
					cause = "native_effect_context_retired"
				}
				b.log.Info("browser page permission recovery released", "module", "browser", "receipt", true,
					"request_id", id, "cause", cause, "callback_state", string(op.callback), "original_callback_replayed", false)
			}
		}
		b.pageAccess.operationMu.Unlock()
		b.retirePagePermissionRecoveryOwners()
		return true
	}
	b.pageAccess.operationMu.Lock()
	ops := make([]*pagePermissionOperation, 0, len(b.pageAccess.operations))
	for _, op := range b.pageAccess.operations {
		if !op.busy && !op.ingressPending && (op.cancelRequested || op.releaseWanted || (op.recovery == "unknown" && op.retryRequested)) {
			ops = append(ops, op)
		}
	}
	b.pageAccess.operationMu.Unlock()
	complete := true
	for _, op := range ops {
		if !b.recoverPagePermissionOperation(host, op) {
			complete = false
		}
	}
	b.projectPagePermissionOperations()
	return complete
}

func (b *browserWiring) recoverPagePermissionOperation(host pagePermissionRecoveryHost, op *pagePermissionOperation) bool {
	b.pageAccess.operationMu.Lock()
	if b.pageAccess.operations[op.base.requestID] != op || op.busy || op.ingressPending {
		b.pageAccess.operationMu.Unlock()
		return true
	}
	op.busy = true
	cancel, release, callback, effectRetired := op.cancelRequested, op.releaseWanted, op.callback, op.effectRetired
	releaseCause := ""
	if release {
		switch {
		case effectRetired || op.recovery == "unavailable":
			releaseCause = "native_effect_context_retired"
		case op.answerSent:
			releaseCause = "answer_sent_readback_unconfirmed"
		case callback == cef.PagePermissionCallbackUnknown || op.recovery == "unknown":
			releaseCause = "callback_outcome_unknown"
		}
	}
	logRelease := releaseCause != "" && !op.releaseLogged
	intent, p := op.intent, op.base
	b.pageAccess.operationMu.Unlock()
	if cancel {
		if callback == cef.PagePermissionCallbackHeld || callback == cef.PagePermissionCallbackUnknown {
			o, err := host.CancelPagePermission(p.requestID, p.profile)
			if err != nil {
				b.pageAccess.operationMu.Lock()
				op.busy = false
				op.recovery = "cancelling"
				if o.NativeReturned {
					op.callback = o.Callback
				}
				b.pageAccess.operationMu.Unlock()
				return false
			}
			b.pageAccess.operationMu.Lock()
			op.callback = o.Callback
			op.base.prompt.ContentRevision++
			b.pageAccess.operationMu.Unlock()
			b.log.Info("browser page permission cancellation observed", "module", "browser", "receipt", true, "request_id", p.requestID,
				"callback_state", string(o.Callback), "native_result", o.NativeResult, "policy_claimed", false, "allow_shadow_written", false)
		}
		intent.Complete(false)
		b.pageAccess.operationMu.Lock()
		op.cancelRequested = false
		op.releaseWanted = true
		op.recovery = "cancelled"
		op.detail = "The pending choice was cancelled. This does not undo an earlier request effect. Finishing native cleanup."
		b.pageAccess.operationMu.Unlock()
		release = true
	}
	if !cancel && !b.pagePermissionOperationCurrent(op) {
		intent.Complete(false)
		b.pageAccess.operationMu.Lock()
		op.releaseWanted = true
		op.recovery = "superseded"
		op.detail = "A newer choice supersedes this intent. The original request will not be replayed. Finishing native cleanup."
		b.pageAccess.operationMu.Unlock()
		release = true
	}
	if !release {
		b.pageAccess.operationMu.Lock()
		op.recovery = "retrying"
		op.detail = "Checking known browser settings against this still-current intent. The original request is not replayed."
		op.retryRequested = false
		b.pageAccess.operationMu.Unlock()
		b.projectPagePermissionOperations()
		result, err := host.ReconcilePagePermissionEffect(p.requestID, p.profile, func() (cef.PagePermissionStamp, error) {
			if !b.pagePermissionOperationCurrent(op) {
				return cef.PagePermissionStamp{}, cef.ErrPagePermissionRuleChanged
			}
			b.pageAccess.operationMu.Lock()
			d, keep := op.decision, op.keep
			b.pageAccess.operationMu.Unlock()
			return b.pagePermissionAdmission(p, d, keep, false)
		})
		if err != nil {
			b.pageAccess.operationMu.Lock()
			op.busy = false
			op.recovery = "unknown"
			op.detail = "Gormlin could not confirm the current setting. The original request is not sent again. Retry with the current settings or cancel this pending choice."
			if result == -3 {
				op.detail = "The setting changed while Gormlin was checking it. The original request is not sent again. Review the current settings or cancel this pending choice."
			}
			if result == 0 {
				op.effectRetired, op.releaseWanted = true, true
				op.recovery = "unavailable"
				op.detail = "The exact native effect context is unavailable. Original delivery is unknown. Cancel this pending choice."
			}
			b.pageAccess.operationMu.Unlock()
			b.log.Warn("browser page permission settings reconciliation unconfirmed", "module", "browser", "receipt", true,
				"request_id", p.requestID, "native_result", result, "native_returned", result != -1,
				"original_callback_replayed", false, "original_resource_delivery", "unconfirmed", "error", err.Error())
			return true // visible unknown/unavailable; another explicit settings retry may be requested
		}
		intent.Complete(true)
		stillCurrent := intent.Current()
		b.pageAccess.operationMu.Lock()
		op.releaseWanted = true
		op.recovery = "applied"
		op.detail = "Known browser setting readbacks are confirmed. Original delivery remains unconfirmed. Finishing native cleanup."
		b.pageAccess.operationMu.Unlock()
		if !stillCurrent {
			b.pageAccess.operationMu.Lock()
			op.recovery = "superseded"
			op.detail = "A newer choice supersedes this intent. Original delivery remains unknown. Finishing native cleanup."
			b.pageAccess.operationMu.Unlock()
		}
		b.log.Info("browser page permission settings reconciled", "module", "browser", "receipt", true, "request_id", p.requestID,
			"intent_current", intent.Current(), "original_callback_replayed", false, "original_resource_delivery", "unconfirmed")
	}
	b.pageAccess.operationMu.Lock()
	op.recovery = "releasing"
	op.detail = "Finishing native effect cleanup. The original request will not be replayed."
	b.pageAccess.operationMu.Unlock()
	b.projectPagePermissionOperations()
	if err := host.ReleasePagePermissionEffect(p.requestID, p.profile); err != nil {
		b.pageAccess.operationMu.Lock()
		op.busy = false
		op.releaseFailures++
		failures := op.releaseFailures
		warn := failures >= 3 && !op.releaseFailureWarned
		if warn {
			op.releaseFailureWarned = true
		}
		b.pageAccess.operationMu.Unlock()
		if warn {
			b.log.Warn("browser page permission effect release failed", "module", "browser", "receipt", true,
				"request_id", p.requestID, "cause", "page_permission_effect_release_failed", "consecutive_failures", failures, "error", err.Error())
		}
		return false
	}
	if logRelease {
		b.pageAccess.operationMu.Lock()
		op.releaseLogged = true
		failures := op.releaseFailures
		b.pageAccess.operationMu.Unlock()
		b.log.Info("browser page permission recovery released", "module", "browser", "receipt", true,
			"request_id", p.requestID, "cause", releaseCause, "callback_state", string(callback),
			"prior_release_failures", failures, "original_callback_replayed", false)
	}
	b.pageAccess.operationMu.Lock()
	terminalCause, finalCallback, remembered := op.terminalCause, op.callback, op.remembered
	if b.pageAccess.operations[p.requestID] == op {
		delete(b.pageAccess.operations, p.requestID)
	}
	b.pageAccess.operationMu.Unlock()
	b.log.Info("browser page permission lifecycle owner released", "module", "browser", "receipt", true,
		"request_id", p.requestID, "terminal_cause", terminalCause, "callback_state", string(finalCallback),
		"remembered_choice_outcome", remembered, "original_callback_replayed", false, "original_resource_delivery", "unconfirmed")
	return true
}

func (b *browserWiring) pagePermissionOperationCurrent(op *pagePermissionOperation) bool {
	b.pageAccess.operationMu.Lock()
	intent, p, d, keep := op.intent, op.base, op.decision, op.keep
	b.pageAccess.operationMu.Unlock()
	if intent != nil {
		return intent.Current()
	}
	state := b.pagePermissionPolicy(cef.PagePermissionPolicyQuery{Profile: p.profile, RequestID: p.requestID, Origin: p.prompt.Origin, Names: p.prompt.Permissions})
	if !state.Valid {
		return false
	}
	for _, r := range state.Rules {
		if r.Pending {
			return false
		}
		if keep == cef.ChromiumKeepsAllow && r.Decision != "allow" {
			return false
		}
		if keep == cef.ChromiumKeepsBlock && r.Decision != "block" {
			return false
		}
		if d == cef.PagePermissionAccept && r.Decision != "" && r.Decision != "allow" {
			return false
		}
	}
	return true
}
