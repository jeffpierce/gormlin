package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"sort"
)

// pagePermissionUnconfirmedText is the only row text for a callback whose answer
// outcome is unknown; BrowserPageAccess.tsx passes it through verbatim.
const pagePermissionUnconfirmedText = "Answer not confirmed. Ask again if you still want it."

func (b *browserWiring) projectPagePermissionOperations() {
	b.pageAccess.projectionMu.Lock()
	defer b.pageAccess.projectionMu.Unlock()
	b.pageAccess.operationMu.Lock()
	rows := make(map[uint64]pendingPagePrompt)
	for id, op := range b.pageAccess.operations {
		if !op.visible || op.ingressPending {
			continue
		}
		p := op.base
		p.prompt.CallbackState = string(op.callback)
		if op.callback == cef.PagePermissionCallbackHeld {
			p.prompt.RecoveryState = op.recovery
			p.prompt.RecoveryDetail = op.detail
			if op.cancelRequested {
				p.prompt.RecoveryState = "cancelling"
				p.prompt.RecoveryDetail = "Cancellation is pending. This request will not be granted or replayed."
			}
		} else {
			p.prompt.RecoveryState = ""
			p.prompt.RecoveryDetail = ""
			if op.answerSent {
				p.prompt.RecoveryDetail = "Answer sent."
			} else if op.callback == cef.PagePermissionCallbackUnknown {
				// An unknown callback may still have had an answer in flight, so the row
				// never carries op.detail (free text the page would render as "Not granted").
				p.prompt.RecoveryDetail = pagePermissionUnconfirmedText
				if op.detail != pagePermissionUnconfirmedText {
					b.log.Debug("browser page permission unknown outcome projected as neutral", "module", "browser", "request_id", id,
						"cause", "unknown_callback_detail_replaced", "recovery_state", op.recovery, "effect_retired", op.effectRetired)
				}
			}
		}
		rows[id] = p
	}
	b.pageAccess.operationMu.Unlock()
	ordered := make([]pendingPagePrompt, 0, len(rows))
	for _, p := range rows {
		ordered = append(ordered, p)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].requestID < ordered[j].requestID })
	b.mu.Lock()
	kept := b.pageAccess.prompts[:0]
	for _, p := range b.pageAccess.prompts {
		if p.appLink != "" {
			kept = append(kept, p)
		}
	}
	b.pageAccess.prompts = kept
	b.pageAccess.recoveries = nil
	var cancel []uint64
	for _, p := range ordered {
		id := p.requestID
		if p.prompt.CallbackState == string(cef.PagePermissionCallbackHeld) {
			if b.tabs[p.handle] == nil || len(b.pageAccess.prompts) >= maxPagePrompts {
				cancel = append(cancel, id)
				continue
			}
			b.pageAccess.prompts = append(b.pageAccess.prompts, p)
		} else {
			if b.tabs[p.handle] == nil {
				p.prompt.TabID = ""
			}
			b.pageAccess.recoveries = append(b.pageAccess.recoveries, p.prompt)
		}
	}
	sort.SliceStable(b.pageAccess.prompts, func(i, j int) bool { return b.pageAccess.prompts[i].asked.Before(b.pageAccess.prompts[j].asked) })
	b.mu.Unlock()
	if len(cancel) > 0 {
		b.pageAccess.operationMu.Lock()
		for _, id := range cancel {
			if op := b.pageAccess.operations[id]; op != nil {
				op.cancelRequested = true
			}
		}
		b.pageAccess.operationMu.Unlock()
		b.wakePagePermissionWork()
	}
	if !b.browserWindowTearingDown() {
		b.postState()
	}
}

func (b *browserWiring) withdrawPagePermissionOperation(ev cef.Event) {
	// Legacy/optional event telemetry is not callback-lifecycle authority.
	// Exact native terminal facts use the pre-enrolled memory port instead.
	b.projectPagePermissionOperations()
}

// CEF UI callback: memory only, no general browser lock, IO/native call or wait.
// The worker owns later projection/logging and has an actual-return join.
func (b *browserWiring) observePagePermissionEffectRetired(id uint64, cause string) {
	b.pageAccess.operationMu.Lock()
	if op := b.pageAccess.operations[id]; op != nil {
		op.effectRetired, op.visible, op.releaseWanted = true, true, true
		if op.callback == cef.PagePermissionCallbackHeld {
			op.callback = cef.PagePermissionCallbackUnknown
		}
		op.recovery = "unavailable"
		op.base.prompt.ContentRevision++
		op.detail = "The exact native effect context retired (" + cause + "). Original delivery is unconfirmed. Cancel this pending choice or wait for exact session retirement."
	}
	b.pageAccess.operationMu.Unlock()
	b.wakePagePermissionWork()
}
