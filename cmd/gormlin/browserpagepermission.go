package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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
	var rules []seam.PagePermissionRule
	if b.pageAccess.current != nil {
		rules, _ = b.pageAccess.current()
	}
	verdict, detail := pageVerdict(rules, origin, req.Names)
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
		prompt := bridge.BrowserPagePermission{ID: strconv.FormatUint(req.RequestID, 10), TabID: tabID, Origin: origin,
			Permissions: req.Names, Media: req.Media, Popup: req.Popup}
		b.mu.Lock()
		b.pageAccess.prompts = append(b.pageAccess.prompts, pendingPagePrompt{requestID: req.RequestID, handle: ev.Handle,
			prompt: prompt, asked: time.Now()})
		b.mu.Unlock()
		b.log.Info("browser page permission awaiting operator", "module", string(seam.ModuleBrowser), "receipt", true,
			"request_id", req.RequestID, "tab_id", tabID, "origin", origin, "permissions", req.Names, "media", req.Media, "popup", req.Popup)
		b.postState()
		b.checkSystemLocation(req.RequestID, origin, req.Names)
	}
}

// answerPagePermission answers CEF without the operator and records why. Only
// a stored allow leaves Chromium holding the grant; every other answer resets it.
func (b *browserWiring) answerPagePermission(req cef.PagePermissionRequest, handle cef.Handle,
	d cef.PagePermissionDecision, decision, cause, origin string) {
	keep := cef.ChromiumKeepsDefault
	if decision == "stored_allow" {
		keep = cef.ChromiumKeepsAllow
	}
	err := b.respondPagePermission(req.RequestID, d, keep)
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "request_id", req.RequestID, "handle", handle,
		"origin", origin, "permissions", req.Names, "decision", decision, "source", "automatic", "cause", cause,
		"chromium_keeps", chromiumKeepsName(keep)}
	if err != nil {
		b.log.Warn("browser page permission answer failed", append(args, "error", err.Error())...)
		return
	}
	b.log.Info("browser page permission decided", args...)
}

func (b *browserWiring) respondPagePermission(id uint64, d cef.PagePermissionDecision, keep cef.ChromiumKeeps) error {
	if b.adapter == nil {
		return errors.New("browser host is not running")
	}
	return b.adapter.host.RespondPagePermission(id, d, keep)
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
	if !removed {
		return
	}
	b.log.Info("browser page permission withdrawn", "module", string(seam.ModuleBrowser), "receipt", true,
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
	secure := b.tabs[p.handle] != nil && b.tabs[p.handle].Secure
	b.mu.Unlock()
	// Allow once: Chromium holds the grant until the page navigates or closes.
	decision, stored, keep := cef.PagePermissionAccept, "", cef.ChromiumKeepsOnce
	switch cmd.Action {
	case bridge.BrowserActionPagePermissionAlways:
		stored, keep = config.PagePermissionAllow, cef.ChromiumKeepsAllow
	case bridge.BrowserActionPagePermissionBlock:
		decision, stored, keep = cef.PagePermissionDeny, config.PagePermissionBlock, cef.ChromiumKeepsDefault
	case bridge.BrowserActionPagePermissionDismiss:
		decision, keep = cef.PagePermissionDismiss, cef.ChromiumKeepsDefault
	}
	if secure && stored != "" {
		// A secure tab's decision is session-only: never settings.json. An
		// Always allow is kept by its in-memory profile, which ends at close.
		stored = ""
		if keep == cef.ChromiumKeepsAllow {
			stored = "session_only"
		}
	}
	if stored != "" && stored != "session_only" {
		for _, name := range p.prompt.Permissions {
			if err := b.storePagePermission(ctx, seam.PagePermissionEdit{Origin: p.prompt.Origin, Permission: name, Decision: seam.PagePermissionChoice(stored)}); err != nil {
				b.log.Error("browser page permission store failed", "effect", "permission_choice_not_remembered", "module", string(seam.ModuleBrowser), "receipt", true,
					"request_id", p.requestID, "origin", p.prompt.Origin, "permission", name, "decision", stored, "error", err.Error())
				return "page_permission_store_failed", err
			}
		}
	}
	code, respondErr := b.resolvePagePrompt(p, decision, keep)
	b.removePagePrompt(p.requestID)
	b.postState()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "request_id", p.requestID, "tab_id", p.prompt.TabID,
		"origin", p.prompt.Origin, "permissions", p.prompt.Permissions, "action", cmd.Action, "stored", stored,
		"chromium_keeps", chromiumKeepsName(keep), "source", "operator", "secure", secure, "waited_ms", time.Since(p.asked).Milliseconds()}
	if respondErr != nil {
		b.log.Warn("browser page permission answer failed", append(args, "effect", "page_permission_prompt_not_answered", "error", respondErr.Error())...)
		return code, respondErr
	}
	b.log.Info("browser page permission decided", args...)
	return "", nil
}

// forgetPagePermission removes one stored rule so the next request asks again.
func (b *browserWiring) forgetPagePermission(ctx context.Context, origin, permission string) error {
	if err := b.storePagePermission(ctx, seam.PagePermissionEdit{Origin: origin, Permission: permission}); err != nil {
		b.log.Error("browser page permission forget failed", "effect", "permission_rule_not_forgotten", "module", string(seam.ModuleBrowser), "receipt", true,
			"origin", origin, "permission", permission, "error", err.Error())
		return err
	}
	b.log.Info("browser page permission forgotten", "module", string(seam.ModuleBrowser), "receipt", true,
		"origin", origin, "permission", permission)
	b.postState()
	return nil
}
