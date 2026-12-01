package main

import (
	"strconv"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Enrollment before native ingress acknowledgment bounds held, queued-terminal
// and retained-effect ownership together. Capacity refusal is native cancel-only.
const maxPagePermissionOperations = 128

type pagePermissionOperation struct {
	base                                                         pendingPagePrompt
	callback                                                     cef.PagePermissionCallbackState
	intent                                                       *sessionPageIntent
	decision                                                     cef.PagePermissionDecision
	keep                                                         cef.ChromiumKeeps
	busy, visible, cancelRequested, releaseWanted, effectRetired bool
	retryRequested                                               bool
	recovery, detail                                             string
	nativeResult                                                 int
	nativeReturned                                               bool
	ingressPending, terminal                                     bool
	terminalState                                                cef.PagePermissionCallbackState
	terminalCause, remembered                                    string
	answerSent, releaseLogged, releaseFailureWarned              bool
	releaseFailures                                              uint32
}

func (b *browserWiring) ensurePagePermissionOperation(req cef.PagePermissionRequest, handle cef.Handle, origin string) *pagePermissionOperation {
	b.mu.Lock()
	tabID := b.tabIDLocked(handle)
	b.mu.Unlock()
	b.pageAccess.operationMu.Lock()
	op := b.pageAccess.operations[req.RequestID]
	if op == nil || op.base.profile != req.Profile || op.base.handle != handle {
		b.pageAccess.operationMu.Unlock()
		return nil
	}
	op.ingressPending = false
	op.base.prompt.TabID = tabID
	terminal := op.terminal
	if terminal && op.terminalState == cef.PagePermissionCallbackGone {
		op.releaseWanted = true
	}
	b.pageAccess.operationMu.Unlock()
	if terminal {
		b.wakePagePermissionWork()
		return nil
	}
	return op
}

func (b *browserWiring) pagePermissionOperation(id string) *pagePermissionOperation {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return nil
	}
	b.pageAccess.operationMu.Lock()
	defer b.pageAccess.operationMu.Unlock()
	return b.pageAccess.operations[n]
}

func (b *browserWiring) wakePagePermissionWork() {
	if wake := b.pageAccess.wakePolicy; wake != nil {
		wake()
	}
}

func (b *browserWiring) showHeldPagePermission(op *pagePermissionOperation) {
	if op == nil {
		return
	}
	b.pageAccess.operationMu.Lock()
	if !op.terminal {
		op.visible = true
	}
	b.pageAccess.operationMu.Unlock()
	b.projectPagePermissionOperations()
}

func (b *browserWiring) finishPagePermissionAnswer(op *pagePermissionOperation, o cef.PagePermissionAnswerObservation, err error) cef.PagePermissionAnswerObservation {
	b.pageAccess.operationMu.Lock()
	if op.terminal && (op.terminalState == cef.PagePermissionCallbackGone || o.Callback == cef.PagePermissionCallbackHeld || o.Callback == cef.PagePermissionCallbackUnknown) {
		o.Callback = op.terminalState // a late body/refusal cannot resurrect held controls
	}
	if op.callback != o.Callback {
		op.base.prompt.ContentRevision++
	}
	op.callback, op.busy = o.Callback, false
	op.nativeResult, op.nativeReturned = o.NativeResult, o.NativeReturned
	requestID := op.base.requestID
	remembered := op.remembered
	intent := op.intent
	switch o.Callback {
	case cef.PagePermissionCallbackHeld:
		op.visible = true
		op.recovery = "waiting"
		op.detail = "The answer was not sent. This exact request is still waiting. Review the current choices or choose Not now."
		if o.NativeReturned && o.NativeResult == -3 {
			op.detail = "The current rule changed. This exact callback is still held. Review the current choices or choose Not now."
		}
		if o.NativeReturned && o.NativeResult == -4 {
			op.detail = "Native shadow ownership could not be reserved. This exact callback is still held and can be cancelled."
		}
		if op.keep == cef.ChromiumKeepsAllow || op.keep == cef.ChromiumKeepsBlock {
			op.detail += " Remembered site choices are separate from this held request."
		}
	case cef.PagePermissionCallbackGone:
		op.releaseWanted = true
		op.recovery = "cancelled"
		op.detail = "The original request is no longer waiting. No answer will be replayed."
		if remembered == "saved" {
			op.detail += " The site choice admitted before withdrawal was saved separately and has not been rolled back."
		}
		if remembered == "partial_or_unconfirmed" {
			op.detail += " Some admitted site choices may already be saved; their durable outcome is separate."
		}
	default:
		op.visible = true
		op.answerSent = o.Callback == cef.PagePermissionCallbackConsumed && o.NativeReturned && o.NativeResult != -2
		if o.ShadowConfirmed {
			op.releaseWanted = true
			op.recovery = "applied"
			op.detail = "Known browser setting readbacks are confirmed. Original device or resource delivery is not confirmed."
		} else {
			op.releaseWanted = true
			op.recovery = "unknown"
			op.detail = "Answer not confirmed. Ask again if you still want it."
			if op.answerSent {
				op.detail = "Answer sent."
			}
		}
		if o.NativeReturned && o.NativeResult == -2 {
			op.detail = "The native request was denied because allow-once capacity was full. It will not be replayed. Current settings can be checked separately."
		}
		if op.effectRetired && !o.ShadowConfirmed {
			op.releaseWanted = true
			op.recovery = "unavailable"
			op.detail = "The exact native effect context retired. Original delivery is unconfirmed. Cancel this pending choice or wait for exact session retirement."
		}
	}
	b.pageAccess.operationMu.Unlock()
	if o.Callback == cef.PagePermissionCallbackHeld || o.Callback == cef.PagePermissionCallbackGone || (o.NativeReturned && o.NativeResult == -2) {
		intent.Complete(false)
	}
	if o.ShadowConfirmed && intent != nil && !intent.Current() {
		b.pageAccess.operationMu.Lock()
		op.recovery = "superseded"
		op.releaseWanted = true
		op.detail = "A newer choice supersedes this intent. The original request will not be replayed. Finishing native cleanup."
		b.pageAccess.operationMu.Unlock()
	}
	b.pageAccess.operationMu.Lock()
	recovery := op.recovery
	b.pageAccess.operationMu.Unlock()
	b.log.Info("browser page permission callback observed", "module", "browser", "receipt", true, "request_id", requestID,
		"callback_state", string(o.Callback), "recovery_state", recovery, "native_returned", o.NativeReturned, "native_result", o.NativeResult, "shadow_confirmed", o.ShadowConfirmed, "answer_error", err != nil,
		"remembered_choice_outcome", remembered)
	b.projectPagePermissionOperations()
	b.wakePagePermissionWork()
	return o
}

func (b *browserWiring) retirePagePermissionOperations(g cef.SecureGeneration) {
	b.pageAccess.operationMu.Lock()
	for id, op := range b.pageAccess.operations {
		if op.base.profile.Secure && op.base.profile.Generation == g {
			delete(b.pageAccess.operations, id)
		}
	}
	b.pageAccess.operationMu.Unlock()
	b.projectPagePermissionOperations()
}
