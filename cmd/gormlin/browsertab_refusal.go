package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logNewTabRefused is the receipt for an operator new tab that created nothing.
func (b *browserWiring) logNewTabRefused(code, cause string) {
	b.log.Warn("browser new tab refused", "effect", "no_new_tab_opened", "module", string(seam.ModuleBrowser), "receipt", true,
		"error_code", code, "cause", cause)
}
