package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The nongranting permission path cancels an exact retained callback/intent.
// It never dispatches Allow, Block, Once or settings reconciliation during close.
func (b *browserWiring) controlRetainedPrompt(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	var code string
	var err error
	if cmd.Action == bridge.BrowserActionPagePermissionDismiss {
		code, err = b.decidePagePermission(ctx, cmd)
	} else {
		code, err = b.decideJSDialog(cmd)
	}
	result.Outcome = "accepted"
	if err != nil {
		result.Outcome = "rejected"
		if code == "js_dialog_answer_unconfirmed" || code == "page_permission_answer_unconfirmed" {
			result.Outcome = seam.BrowserOutcomeEffectInterrupted
		}
		result.ErrorCode, result.Error = code, err.Error()
	}
	return result
}
