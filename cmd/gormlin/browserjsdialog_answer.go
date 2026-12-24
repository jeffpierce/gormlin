package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// answerJSDialog answers one pending dialog. The first result is the error_code
// a reply carries on failure. source is "operator" or "agent".
func (b *browserWiring) answerJSDialog(id string, accept bool, text, source string) (pendingJSDialog, string, error) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return pendingJSDialog{}, "js_dialog_unknown", fmt.Errorf("JavaScript dialog %q is not waiting", id)
	}
	b.mu.Lock()
	var held *pendingJSDialog
	for i := range b.pageAccess.dialogs {
		if b.pageAccess.dialogs[i].dialogID == n {
			held = &b.pageAccess.dialogs[i]
		}
	}
	if held == nil {
		b.mu.Unlock()
		return pendingJSDialog{}, "js_dialog_unknown", fmt.Errorf("JavaScript dialog %s is not waiting", id)
	}
	d := *held
	b.mu.Unlock()
	if d.dialog.Kind != seam.BrowserJSDialogPrompt {
		text = "" // only a prompt carries input
	}
	respondErr := b.respondJSDialog(n, accept, text)
	if respondErr == nil || errors.Is(respondErr, cef.ErrJSDialogGone) {
		b.removeJSDialog(n)
	}
	b.postState()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", n, "tab_id", d.dialog.TabID,
		"kind", string(d.dialog.Kind), "origin", d.dialog.Origin, "accepted", accept, "input_units", len(utf16.Encode([]rune(text))),
		"source", source, "secure", d.secure, "waited_ms", time.Since(d.raised).Milliseconds()}
	if respondErr != nil {
		code := "js_dialog_gone"
		effect := "js_dialog_no_longer_pending"
		if !errors.Is(respondErr, cef.ErrJSDialogGone) {
			code = "js_dialog_answer_failed"
			effect = "js_dialog_not_answered"
			var dispatch *cef.DispatchError
			if errors.As(respondErr, &dispatch) && dispatch.EffectStarted {
				code, effect = "js_dialog_answer_unconfirmed", "js_dialog_answer_unconfirmed"
			}
		}
		b.log.Warn("browser js dialog answer failed", append(args, "effect", effect, "error_code", code, "error", respondErr.Error())...)
		return d, code, respondErr
	}
	b.log.Info("browser js dialog decided", append(args, "decision", "answered")...)
	b.closePromptAnswered(d, accept, source)
	return d, "", nil
}

// decideJSDialog applies the operator's choice on one pending dialog.
func (b *browserWiring) decideJSDialog(cmd bridge.BrowserControlEvent) (string, error) {
	_, code, err := b.answerJSDialog(cmd.RequestID, cmd.Action == bridge.BrowserActionJSDialogAccept, cmd.Text, "operator")
	return code, err
}

// answerToolDialog is browser handle_dialog: the same answer the operator's
// modal gives, under the browser mutation admission the context carries.
func (b *browserWiring) answerToolDialog(ctx context.Context, dialogID string, accept bool, text string) browsertools.DialogReceipt {
	execution := tools.ExecutionContextFrom(ctx)
	action := "dismiss"
	if accept {
		action = "accept"
	}
	r := browsertools.DialogReceipt{OperationID: seam.NewOpaqueID(), ParentOperationID: execution.OperationID,
		ToolCallID: execution.ToolCallID, ConfigRevision: execution.ConfigRevision, Action: action, DialogID: dialogID, Outcome: "done"}
	if err := b.driveSiteDialog(ctx, dialogID); err != nil {
		r.Outcome, r.ErrorCode, r.Error = "rejected", "site_rules_unavailable", err.Error()
		return r
	}
	d, code, err := b.answerJSDialog(dialogID, accept, text, "agent")
	r.TabID, r.Kind = d.dialog.TabID, string(d.dialog.Kind)
	if err != nil {
		r.Outcome, r.ErrorCode, r.Error = "rejected", code, err.Error()
		if code == "js_dialog_answer_unconfirmed" {
			r.Outcome = "effect_interrupted"
		}
	}
	return r
}

// toolDialogLocked is the dialog the tab's page is blocked in, as the agent sees
// it (list_tabs). Caller holds b.mu; a secure tab is never listed, so never here.
func (b *browserWiring) toolDialogLocked(tabID string) *browsertools.DialogInfo {
	for _, d := range b.pageAccess.dialogs {
		if d.dialog.TabID == tabID && !d.secure {
			return &browsertools.DialogInfo{ID: d.dialog.ID, Kind: string(d.dialog.Kind), PageURL: d.pageURL, Origin: d.dialog.Origin,
				Message: d.dialog.Message, Truncated: d.dialog.Truncated, DefaultText: d.dialog.DefaultText}
		}
	}
	return nil
}

func (b *browserWiring) respondJSDialog(id uint64, accept bool, text string) error {
	if b.pageAccess.respond != nil {
		return b.pageAccess.respond(id, accept, text)
	}
	if b.adapter == nil {
		return errors.New("browser host is not running")
	}
	return b.adapter.host.RespondJSDialog(id, accept, text)
}
