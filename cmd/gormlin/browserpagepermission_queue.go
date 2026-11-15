package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"strconv"
)

// The operation owner survives both visible queue capacity and native dispatch
// refusal. A request without a visible slot goes to bounded nongranting cancel.
func (b *browserWiring) queuePagePermission(req cef.PagePermissionRequest, handle cef.Handle, origin string) {
	op := b.pagePermissionOperation(strconv.FormatUint(req.RequestID, 10))
	if op != nil {
		b.showHeldPagePermission(op)
		b.checkSystemLocation(req.RequestID, origin, req.Names)
	}
}
