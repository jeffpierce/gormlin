package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

func (b *browserWiring) reconcileNativeJSDialogs(events []cef.Event) {
	current := make(map[uint64]cef.Event, len(events))
	for _, ev := range events {
		current[ev.JSDialog.DialogID] = ev
	}
	b.mu.Lock()
	known := make(map[uint64]bool, len(b.pageAccess.dialogs))
	var removed []uint64
	for _, d := range b.pageAccess.dialogs {
		known[d.dialogID] = true
		if _, ok := current[d.dialogID]; !ok {
			removed = append(removed, d.dialogID)
		}
	}
	b.mu.Unlock()
	for _, id := range removed {
		b.resetJSDialog(cef.Event{Kind: cef.EventJSDialogReset, JSDialog: cef.JSDialogRequest{DialogID: id, ResetCause: "native_settled"}})
	}
	for _, ev := range events {
		if !known[ev.JSDialog.DialogID] {
			b.observeJSDialog(ev)
		}
	}
}
