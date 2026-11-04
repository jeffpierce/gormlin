package main

import (
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logNewTabRefused is the receipt for an operator new tab that created nothing.
func (b *browserWiring) logNewTabRefused(code, cause string) {
	b.log.Warn("browser new tab refused", "effect", "no_new_tab_opened", "module", string(seam.ModuleBrowser), "receipt", true,
		"error_code", code, "cause", cause)
}

// newTabTargetCauseLocked names which target check refused a new tab. Caller holds b.mu.
func (b *browserWiring) newTabTargetCauseLocked(cmd bridge.BrowserControlEvent) string {
	switch {
	case b.targetID == "":
		return "the Browser engine has no target yet: " + b.reason
	case cmd.TargetID != b.targetID || cmd.Generation != b.generation:
		return "the request was made for an earlier Browser target"
	case cmd.ActiveTabID != "" && cmd.ActiveTabID != b.activeTabID:
		return "the active Browser tab changed before the request arrived"
	default:
		return "the page document changed before the request arrived"
	}
}
