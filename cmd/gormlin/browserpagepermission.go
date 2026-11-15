package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pageVerdict folds the stored decisions for every permission a request names.
// A single block wins, every name allowed is allow, anything else asks the project lead.
func pageVerdict(rules []seam.PagePermissionRule, origin string, names []string) (verdict, detail string) {
	allowed := 0
	for _, name := range names {
		switch d := config.PagePermissionDecision(rules, origin, name); d {
		case config.PagePermissionBlock:
			return "block", name
		case config.PagePermissionAllow:
			allowed++
		case "":
		default:
			return "invalid", name + "=" + d
		}
	}
	if len(names) > 0 && allowed == len(names) {
		return "allow", ""
	}
	return "prompt", ""
}

func (b *browserWiring) observePagePermission(ev cef.Event) {
	req := ev.PagePermission
	origin, ok := canonicalPageOrigin(req.Origin)
	if b.ensurePagePermissionOperation(req, ev.Handle, origin) == nil {
		return
	}
	if !ok {
		b.answerPagePermission(req, ev.Handle, cef.PagePermissionDeny, "refused", "origin_unusable", "")
		return
	}
	b.mu.Lock()
	tabID := b.tabIDLocked(ev.Handle)
	full := len(b.pageAccess.prompts) >= maxPagePrompts
	b.mu.Unlock()
	if tabID == "" {
		b.answerPagePermission(req, ev.Handle, cef.PagePermissionDismiss, "refused", "no_tab_to_anchor", origin)
		return
	}
	verdict, detail := b.pagePermissionVerdict(req.Profile, origin, req.Names)
	switch verdict {
	case "allow":
		// An Always-allow rule stays mirrored in Chromium: pages check it at use.
		b.answerPagePermission(req, ev.Handle, cef.PagePermissionAccept, "stored_allow", "stored_rule", origin)
		b.checkSystemLocation(req.RequestID, origin, req.Names)
	case "block":
		b.answerPagePermission(req, ev.Handle, cef.PagePermissionDeny, "stored_block", "stored_rule:"+detail, origin)
	case "invalid":
		b.answerPagePermission(req, ev.Handle, cef.PagePermissionDeny, "refused", "stored_rule_invalid:"+detail, origin)
	default:
		if full {
			b.answerPagePermission(req, ev.Handle, cef.PagePermissionDeny, "refused", "too_many_pending", origin)
			return
		}
		b.queuePagePermission(req, ev.Handle, origin)
	}
}

// answerPagePermission answers CEF without the operator and records why. Only
// a stored allow leaves Chromium holding the grant; every other answer resets it.
func (b *browserWiring) answerPagePermission(req cef.PagePermissionRequest, handle cef.Handle,
	d cef.PagePermissionDecision, decision, cause, origin string) {
	b.answerOwnedPagePermission(req, handle, d, decision, cause, origin)
}

// withdrawPagePermission drops a prompt CEF or a closing tab took back.
func (b *browserWiring) removePagePrompt(id uint64) (pendingPagePrompt, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	removed, kept := false, b.pageAccess.prompts[:0]
	var gone pendingPagePrompt
	for _, p := range b.pageAccess.prompts {
		if p.requestID == id {
			removed, gone = true, p
			continue
		}
		kept = append(kept, p)
	}
	b.pageAccess.prompts = kept
	return gone, removed
}

func (b *browserWiring) withdrawPagePermission(ev cef.Event) {
	id := ev.PagePermission.RequestID
	gone, removed := b.removePagePrompt(id)
	b.withdrawPagePermissionOperation(ev)
	if !removed {
		return
	}
	b.log.Info("browser page permission native ownership changed", "module", string(seam.ModuleBrowser), "receipt", true,
		"request_id", id, "tab_id", gone.prompt.TabID, "origin", gone.prompt.Origin, "cause", ev.PagePermission.WithdrawCause,
		"waited_ms", time.Since(gone.asked).Milliseconds())
	if !b.browserWindowTearingDown() {
		b.postState()
	}
}

// storePagePermission writes one rule through the config authority. A failed
// write is returned; nothing is answered to the page on a failed store.
func (b *browserWiring) storePagePermission(ctx context.Context, edit seam.PagePermissionEdit) error {
	if b.pageAccess.config == nil || b.pageAccess.current == nil {
		return errors.New("configuration authority is not wired to the browser")
	}
	_, revision := b.pageAccess.current()
	receipt, err := b.pageAccess.config.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(),
		ExpectedRevision: revision, Patch: seam.ConfigPatch{PagePermission: &edit},
		Source: "browser-page-permission", Endpoint: &b.ownerEndpoint})
	if err != nil {
		return err
	}
	if receipt.Outcome != "applied" {
		return fmt.Errorf("%s (%s)", receipt.Message, receipt.Outcome)
	}
	return nil
}

// decidePagePermission applies the operator's choice on one pending prompt.
// The first result is the error_code the reply carries on failure.
func (b *browserWiring) decidePagePermission(ctx context.Context, cmd bridge.BrowserControlEvent) (string, error) {
	if op := b.pagePermissionOperation(cmd.RequestID); op != nil {
		return b.decideOwnedPagePermission(ctx, cmd, op)
	}
	b.mu.Lock()
	var prompt *pendingPagePrompt
	for i := range b.pageAccess.prompts {
		if b.pageAccess.prompts[i].prompt.ID == cmd.RequestID {
			prompt = &b.pageAccess.prompts[i]
		}
	}
	if prompt == nil {
		b.mu.Unlock()
		return "page_permission_unknown", fmt.Errorf("page permission request %s is not waiting", cmd.RequestID)
	}
	p := *prompt
	if p.appLink == "" {
		b.mu.Unlock()
		return "page_permission_gone", fmt.Errorf("this native request is no longer owned")
	}
	if cmd.Action == bridge.BrowserActionPagePermissionReconcile {
		b.mu.Unlock()
		return "page_permission_changed", fmt.Errorf("application-link requests do not own native setting retries")
	}
	if cmd.RequestRevision != p.prompt.ContentRevision || p.deciding {
		b.mu.Unlock()
		return "page_permission_changed", fmt.Errorf("this request changed or is already being answered; review its current choices")
	}
	prompt.deciding = true
	secure := p.profile.Secure
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for i := range b.pageAccess.prompts {
			if b.pageAccess.prompts[i].requestID == p.requestID {
				b.pageAccess.prompts[i].deciding = false
			}
		}
	}()
	if cmd.Action != bridge.BrowserActionPagePermissionDismiss && !b.pagePermissionProfileCurrent(p.profile) {
		return "page_permission_waiting", fmt.Errorf("the profile is closing; this request can still be dismissed")
	}
	// This branch owns an app-link request only. Once remembers no future
	// approval; a native page callback uses its separate retained operation.
	decision, stored, keep := cef.PagePermissionAccept, "", cef.ChromiumKeepsOnce
	var settleSession func(bool)
	var rememberedIntent *sessionPageIntent
	switch cmd.Action {
	case bridge.BrowserActionPagePermissionAlways:
		stored, keep = config.PagePermissionAllow, cef.ChromiumKeepsAllow
	case bridge.BrowserActionPagePermissionBlock:
		decision, stored, keep = cef.PagePermissionDeny, config.PagePermissionBlock, cef.ChromiumKeepsBlock
	case bridge.BrowserActionPagePermissionDismiss:
		decision, keep = cef.PagePermissionDismiss, cef.ChromiumKeepsDefault
	}
	if secure && stored != "" {
		var err error
		var intent *sessionPageIntent
		intent, err = b.rememberSecurePageChoice(p, stored)
		if err != nil {
			return "page_permission_session_unavailable", err
		}
		settleSession = intent.Complete
		p.intentID = intent.id
		rememberedIntent = intent
		stored = "session_only:" + stored
	}
	if stored != "" && !secure {
		for _, name := range p.prompt.Permissions {
			if err := b.storePagePermission(ctx, seam.PagePermissionEdit{Origin: p.prompt.Origin, Permission: name, Decision: seam.PagePermissionChoice(stored)}); err != nil {
				b.log.Error("browser page permission store failed", "effect", "permission_choice_not_remembered", "module", string(seam.ModuleBrowser), "receipt", true,
					"request_id", p.requestID, "origin", p.prompt.Origin, "permission", name, "decision", stored, "error", err.Error())
				return "page_permission_store_failed", err
			}
		}
	}
	code, respondErr := b.resolvePagePrompt(p, decision, keep, settleSession)
	if settleSession != nil && (p.appLink != "" || respondErr != nil) {
		var dispatch *cef.DispatchError
		uncertain := errors.As(respondErr, &dispatch) && dispatch.EffectStarted
		if p.appLink != "" {
			settleSession(true)
			if !rememberedIntent.Current() {
				stored = "superseded"
			}
		} else if !uncertain {
			settleSession(false)
		}
		if p.appLink == "" && !uncertain {
			stored = "not_remembered"
		}
	}
	var interrupted *cef.DispatchError
	retainedShadow := errors.Is(respondErr, cef.ErrPagePermissionShadowUnavailable) && !(errors.As(respondErr, &interrupted) && interrupted.EffectStarted)
	if errors.Is(respondErr, cef.ErrPagePermissionRuleChanged) || errors.Is(respondErr, cef.ErrPagePermissionRulePending) || retainedShadow {
		return "page_permission_changed", respondErr // callback and prompt remain owned
	}
	b.removePagePrompt(p.requestID)
	b.postState()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "request_id", p.requestID, "tab_id", p.prompt.TabID,
		"origin", p.prompt.Origin, "permissions", p.prompt.Permissions, "action", cmd.Action, "stored", stored,
		"chromium_keeps", chromiumKeepsName(keep), "source", "operator", "secure", secure, "waited_ms", time.Since(p.asked).Milliseconds()}
	if respondErr != nil {
		b.log.Warn("browser page permission answer failed", append(args, "effect", "page_permission_answer_not_confirmed", "error", respondErr.Error())...)
		return code, respondErr
	}
	b.log.Info("browser page permission decided", args...)
	return "", nil
}

// forgetPagePermission removes one stored rule so the next request asks again.
func (b *browserWiring) forgetPagePermission(ctx context.Context, origin, permission string) error {
	logOrigin, logPermission := config.PagePermissionReceiptTarget(origin, permission)
	if err := b.storePagePermission(ctx, seam.PagePermissionEdit{Origin: origin, Permission: permission}); err != nil {
		b.log.Error("browser page permission forget failed", "effect", "permission_rule_not_forgotten", "module", string(seam.ModuleBrowser), "receipt", true,
			"origin", logOrigin, "permission", logPermission, "cause", "configuration_removal_failed")
		return err
	}
	b.log.Info("browser page permission forgotten", "module", string(seam.ModuleBrowser), "receipt", true,
		"origin", logOrigin, "permission", logPermission)
	b.postState()
	return nil
}
