package main

import (
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logControlRefused is the receipt for an operator browser control that did
// nothing: the action, its refusal code and cause, the input owner, and the
// target and generation the request named against the ones the host held.
func (b *browserWiring) logControlRefused(cmd bridge.BrowserControlEvent, held browserTargetBinding, owner seam.BrowserOwnership, code, cause string) {
	b.log.Warn("browser control refused", "effect", "browser_control_not_performed", "module", string(seam.ModuleBrowser), "receipt", true,
		"action", string(cmd.Action), "tab_id", cmd.TabID, "error_code", code, "cause", cause, "owner_state", string(owner.State),
		"request_target_id", cmd.TargetID, "request_generation", cmd.Generation,
		"target_id", held.targetID, "generation", held.generation)
}

// controlTargetCauseLocked names which target check refused a control. Only a
// new tab may act with no page attached. Caller holds b.mu.
func (b *browserWiring) controlTargetCauseLocked(cmd bridge.BrowserControlEvent, newTab bool) string {
	if !newTab && b.targetID != "" && !b.attached {
		return "the Browser page is not attached"
	}
	return b.newTabTargetCauseLocked(cmd)
}

// ownerRefusalText is the sentence the chrome shows for a control refused
// because the operator does not hold the Browser's input.
func ownerRefusalText(state seam.BrowserOwnerState) string {
	switch state {
	case seam.BrowserOwnerAgent:
		return "An agent is using the Browser. Take the wheel to do this."
	case seam.BrowserOwnerTransition:
		return "Browser input is changing hands. Try again in a moment."
	default:
		return "Browser input ownership is unavailable, so this was not done."
	}
}
