package main

import (
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logControlRefused is the receipt for an operator browser control that did
// nothing: the action, its refusal code and cause, the input owner, and the
// target and generation the host held.
func (b *browserWiring) logControlRefused(cmd bridge.BrowserControlEvent, held browserTargetBinding, owner seam.BrowserOwnership, code, cause string) {
	b.log.Warn("browser control refused", "effect", "browser_control_not_performed", "module", string(seam.ModuleBrowser), "receipt", true,
		"action", string(cmd.Action), "tab_id", cmd.TabID, "error_code", code, "cause", cause, "owner_state", string(owner.State),
		"target_id", held.targetID, "generation", held.generation)
}

// controlTargetCauseLocked says, in words the chrome shows, why a control that
// needs a page found none. Only a new tab may act with no page attached.
// Caller holds b.mu.
func (b *browserWiring) controlTargetCauseLocked() string {
	if b.targetID == "" {
		return "The browser has not started yet: " + b.reason
	}
	return "The browser page is not attached."
}
