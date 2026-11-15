package main

import (
	"fmt"
	"strconv"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func (b *browserWiring) answerOwnedPagePermission(req cef.PagePermissionRequest, handle cef.Handle, d cef.PagePermissionDecision, decision, cause, origin string) {
	op := b.pagePermissionOperation(strconv.FormatUint(req.RequestID, 10))
	if op == nil {
		return
	} // never recreate a terminal or ingress-refused operation
	b.pageAccess.operationMu.Lock()
	if op.busy || op.terminal || op.callback != cef.PagePermissionCallbackHeld {
		b.pageAccess.operationMu.Unlock()
		return
	}
	if d == cef.PagePermissionDismiss || cause == "origin_unusable" || cause == "no_tab_to_anchor" || cause == "too_many_pending" {
		op.cancelRequested = true
		b.pageAccess.operationMu.Unlock()
		b.wakePagePermissionWork()
		return
	}
	op.busy = true
	keep := cef.ChromiumKeepsDefault
	if decision == "stored_allow" {
		keep = cef.ChromiumKeepsAllow
	} else if decision == "stored_block" {
		keep = cef.ChromiumKeepsBlock
	}
	op.decision, op.keep = d, keep
	p := op.base
	b.pageAccess.operationMu.Unlock()
	host := b.pagePermissionHost()
	if host == nil {
		b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackHeld}, fmt.Errorf("browser host unavailable"))
		return
	}
	o, err := host.RespondPagePermissionCurrent(p.requestID, d, keep, p.profile,
		func() (cef.PagePermissionStamp, error) { return b.pagePermissionCallbackAdmission(p, d, keep, false) }, nil)
	b.finishPagePermissionAnswer(op, o, err)
}
