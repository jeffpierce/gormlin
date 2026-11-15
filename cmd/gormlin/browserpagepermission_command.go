package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *browserWiring) decideOwnedPagePermission(ctx context.Context, cmd bridge.BrowserControlEvent, op *pagePermissionOperation) (string, error) {
	b.pageAccess.operationMu.Lock()
	if b.pageAccess.operations[op.base.requestID] != op || cmd.RequestRevision != op.base.prompt.ContentRevision || op.busy || op.ingressPending {
		b.pageAccess.operationMu.Unlock()
		return "page_permission_changed", fmt.Errorf("this request changed or is being processed; review its current state")
	}
	if cmd.Action == bridge.BrowserActionPagePermissionDismiss {
		op.cancelRequested = true
		op.visible = true
		op.base.prompt.ContentRevision++
		b.pageAccess.operationMu.Unlock()
		b.projectPagePermissionOperations()
		b.wakePagePermissionWork()
		return "", nil // accepted cancellation request, not completed effect
	}
	if cmd.Action == bridge.BrowserActionPagePermissionReconcile {
		if op.callback == cef.PagePermissionCallbackHeld || op.callback == cef.PagePermissionCallbackGone || op.releaseWanted || op.recovery == "unavailable" || op.cancelRequested {
			b.pageAccess.operationMu.Unlock()
			return "page_permission_changed", fmt.Errorf("this row cannot retry settings; review its current choices or cancel it")
		}
		op.recovery = "unknown"
		op.retryRequested = true
		b.pageAccess.operationMu.Unlock()
		b.projectPagePermissionOperations()
		b.wakePagePermissionWork()
		return "", nil
	}
	if op.terminal || op.callback != cef.PagePermissionCallbackHeld || op.cancelRequested {
		b.pageAccess.operationMu.Unlock()
		return "page_permission_changed", fmt.Errorf("the original callback cannot be answered again; only current settings can be retried")
	}
	op.busy = true
	op.visible = true
	op.recovery = "retrying"
	op.detail = "Sending this answer to the exact held request. Remembered choices and request delivery are separate outcomes."
	p := op.base
	b.pageAccess.operationMu.Unlock()
	if !b.pagePermissionProfileCurrent(p.profile) {
		return b.pagePermissionHeldFailure(op, "the profile is closing; the request is still held and can be cancelled")
	}
	d, keep, stored := cef.PagePermissionAccept, cef.ChromiumKeepsOnce, ""
	switch cmd.Action {
	case bridge.BrowserActionPagePermissionAlways:
		stored, keep = config.PagePermissionAllow, cef.ChromiumKeepsAllow
	case bridge.BrowserActionPagePermissionBlock:
		d, stored, keep = cef.PagePermissionDeny, config.PagePermissionBlock, cef.ChromiumKeepsBlock
	case bridge.BrowserActionPagePermissionAllowOnce:
	default:
		return b.pagePermissionHeldFailure(op, "this is not an answer to the current held callback")
	}
	var intent *sessionPageIntent
	if stored != "" {
		b.pageAccess.operationMu.Lock()
		op.remembered = "saving"
		b.pageAccess.operationMu.Unlock()
		if p.profile.Secure {
			var err error
			intent, err = b.rememberSecurePageChoice(p, stored)
			if err != nil {
				return b.pagePermissionHeldFailure(op, err.Error())
			}
			p.intentID = intent.id
			b.pageAccess.operationMu.Lock()
			op.remembered = "session_pending"
			b.pageAccess.operationMu.Unlock()
		} else {
			for _, name := range p.prompt.Permissions {
				if err := b.storePagePermission(ctx, seam.PagePermissionEdit{Origin: p.prompt.Origin, Permission: name, Decision: seam.PagePermissionChoice(stored)}); err != nil {
					b.pageAccess.operationMu.Lock()
					op.remembered = "partial_or_unconfirmed"
					b.pageAccess.operationMu.Unlock()
					return b.pagePermissionHeldFailure(op, "saving all requested choices was not confirmed; some site choices may already be saved")
				}
			}
			b.pageAccess.operationMu.Lock()
			op.remembered = "saved"
			b.pageAccess.operationMu.Unlock()
		}
	}
	b.pageAccess.operationMu.Lock()
	op.intent, op.base.intentID, op.decision, op.keep = intent, p.intentID, d, keep
	b.pageAccess.operationMu.Unlock()
	b.projectPagePermissionOperations()
	if !b.pagePermissionCallbackCurrent(p) {
		intent.Complete(false)
		err := fmt.Errorf("%s", b.pagePermissionEndedMessage(op))
		b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackGone}, err)
		return "page_permission_gone", err
	}
	var settle func(bool)
	if intent != nil {
		settle = intent.Complete
	}
	host := b.pagePermissionHost()
	if host == nil {
		intent.Complete(false)
		return b.pagePermissionHeldFailure(op, "the native owner is unavailable; the exact request remains held for cancellation")
	}
	o, err := host.RespondPagePermissionCurrent(p.requestID, d, keep, p.profile,
		func() (cef.PagePermissionStamp, error) {
			return b.pagePermissionCallbackAdmission(p, d, keep, intent != nil)
		}, settle)
	o = b.finishPagePermissionAnswer(op, o, err)
	if err == nil {
		return "", nil
	}
	switch o.Callback {
	case cef.PagePermissionCallbackHeld:
		return "page_permission_waiting", fmt.Errorf("the answer was not applied; the exact callback remains held: %w", err)
	case cef.PagePermissionCallbackGone:
		return "page_permission_gone", fmt.Errorf("%s: %w", b.pagePermissionEndedMessage(op), err)
	default:
		if o.NativeReturned && o.NativeResult == -2 {
			return "page_permission_capacity_refused", err
		}
		return "page_permission_answer_unconfirmed", err
	}
}

func (b *browserWiring) pagePermissionHeldFailure(op *pagePermissionOperation, message string) (string, error) {
	b.pageAccess.operationMu.Lock()
	if op.terminal {
		state := op.terminalState
		b.pageAccess.operationMu.Unlock()
		err := fmt.Errorf("%s; the native callback has ended, and any remembered-choice outcome is separate", message)
		b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: state}, err)
		return "page_permission_gone", err
	}
	op.busy = false
	op.visible = true
	op.recovery = "waiting"
	op.detail = message
	b.pageAccess.operationMu.Unlock()
	b.projectPagePermissionOperations()
	return "page_permission_waiting", fmt.Errorf("%s", message)
}
