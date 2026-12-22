package main

import (
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// CEF ports below do bounded memory work only. No b.mu, IO/native calls,
// callbacks under locks, or waiting for event-consumer progress.
func (b *browserWiring) admitPagePermissionOperation(req cef.PagePermissionRequest, handle cef.Handle) bool {
	origin, _ := canonicalPageOrigin(req.Origin)
	op := &pagePermissionOperation{callback: cef.PagePermissionCallbackHeld, ingressPending: true,
		base: pendingPagePrompt{requestID: req.RequestID, handle: handle, popupID: req.PopupID, profile: req.Profile, asked: time.Now(),
			prompt: bridge.BrowserPagePermission{ID: strconv.FormatUint(req.RequestID, 10), Origin: origin,
				Permissions: append([]string(nil), req.Names...), Media: req.Media, Popup: req.Popup, Scope: pagePermissionScope(req.Profile), ContentRevision: 1}}}
	b.pageAccess.operationMu.Lock()
	defer b.pageAccess.operationMu.Unlock()
	if b.pageAccess.operations == nil {
		b.pageAccess.operations = make(map[uint64]*pagePermissionOperation)
	}
	if b.pageAccess.operations[req.RequestID] != nil || len(b.pageAccess.operations) >= maxPagePermissionOperations {
		return false
	}
	b.pageAccess.operations[req.RequestID] = op
	return true
}

func (b *browserWiring) refusePagePermissionIngress(profile cef.PagePermissionProfile, id uint64) {
	b.pageAccess.operationMu.Lock()
	if op := b.pageAccess.operations[id]; op != nil && op.base.profile == profile {
		op.ingressPending = false
	}
	b.pageAccess.operationMu.Unlock()
}

func (b *browserWiring) observePagePermissionTerminal(profile cef.PagePermissionProfile, id uint64, state cef.PagePermissionCallbackState, cause string) {
	b.pageAccess.operationMu.Lock()
	if op := b.pageAccess.operations[id]; op != nil && op.base.profile == profile && !op.terminal {
		op.terminal, op.terminalState, op.terminalCause = true, state, cause
		op.callback = state
		op.base.prompt.ContentRevision++
		if state == cef.PagePermissionCallbackGone {
			op.releaseWanted = true
			op.recovery = "cancelled"
			op.detail = "The native callback ended (" + cause + "). It cannot be answered again. An action admitted earlier may still finish its separate remembered-choice outcome."
		} else if !op.busy {
			if cause == "cancelled" {
				op.releaseWanted = true
				op.recovery = "cancelled"
			} else {
				op.visible, op.releaseWanted = true, true
				op.recovery = "unknown"
			}
			op.detail = "Native callback ownership ended. Original resource delivery is unconfirmed; the callback will not be replayed."
		}
	}
	b.pageAccess.operationMu.Unlock()
	b.wakePagePermissionWork()
}

func (b *browserWiring) pagePermissionCallbackCurrent(p pendingPagePrompt) bool {
	b.pageAccess.operationMu.Lock()
	defer b.pageAccess.operationMu.Unlock()
	op := b.pageAccess.operations[p.requestID]
	return op != nil && op.base.profile == p.profile && !op.terminal && op.callback == cef.PagePermissionCallbackHeld
}

func (b *browserWiring) pagePermissionCallbackAdmission(p pendingPagePrompt, d cef.PagePermissionDecision, keep cef.ChromiumKeeps, claim bool) (cef.PagePermissionStamp, error) {
	if !b.pagePermissionCallbackCurrent(p) {
		return cef.PagePermissionStamp{}, cef.ErrPagePermissionGone
	}
	return b.pagePermissionAdmission(p, d, keep, claim)
}

func (b *browserWiring) pagePermissionEndedMessage(op *pagePermissionOperation) string {
	b.pageAccess.operationMu.Lock()
	remembered := op.remembered
	b.pageAccess.operationMu.Unlock()
	message := "The original callback ended without a confirmed answer and will not be replayed."
	switch remembered {
	case "saved":
		return "The site choice admitted while this request was current was saved separately and was not rolled back. " + message
	case "partial_or_unconfirmed":
		return "Some admitted site choices may already be saved; no rollback was performed. " + message
	case "session_pending":
		return "The secure-session intent was not accepted for this ended callback. " + message
	default:
		return message
	}
}
