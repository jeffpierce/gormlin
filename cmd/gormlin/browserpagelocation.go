package main

import (
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/oslocation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// checkSystemLocation asks the operating system, off the event path, whether
// it will give Chromium a position for a waiting location prompt. Chromium
// reads positions from that same system service, so when it will refuse,
// the prompt says so (and offers the settings page where the host can open
// it) instead of the site failing after Allow with no reason given.
func (b *browserWiring) checkSystemLocation(requestID uint64, origin string, names []string) {
	if !slices.Contains(names, "location") {
		return
	}
	if !oslocation.Checks {
		b.log.Info("browser page location system check", "module", string(seam.ModuleBrowser), "request_id", requestID,
			"origin", origin, "system_location", "not_checked", "cause", oslocation.Check().Cause)
		return
	}
	b.startBrowserSettlement(func() {
		started := time.Now()
		access := oslocation.Check()
		args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "request_id", requestID,
			"origin", origin, "system_location", string(access.State), "cause", access.Cause,
			"settings_page", access.Settings, "elapsed_ms", time.Since(started).Milliseconds()}
		var note seam.BrowserSystemLocation
		switch access.State {
		case oslocation.Off:
			note = seam.BrowserSystemLocationOff
		case oslocation.NoService:
			note = seam.BrowserSystemLocationNoService
		case oslocation.Unknown:
			b.log.Warn("browser page location system check failed", append(args, "effect", "prompt_shows_no_system_note")...)
			return
		default:
			b.log.Info("browser page location system check", args...)
			return
		}
		b.mu.Lock()
		shown := false
		for i := range b.pageAccess.prompts {
			if b.pageAccess.prompts[i].requestID == requestID {
				b.pageAccess.prompts[i].prompt.SystemLocation = note
				b.pageAccess.prompts[i].prompt.SystemLocationSettings = access.Settings
				shown = true
			}
		}
		b.mu.Unlock()
		b.pageAccess.operationMu.Lock()
		if op := b.pageAccess.operations[requestID]; op != nil && op.callback == "held" {
			op.base.prompt.SystemLocation = note
			op.base.prompt.SystemLocationSettings = access.Settings
		}
		b.pageAccess.operationMu.Unlock()
		effect := "site_gets_no_position_after_allow; prompt_notes_it"
		if !shown {
			effect = "site_gets_no_position_after_allow; no_waiting_prompt_to_note"
		}
		b.log.Warn("browser page location unavailable from system", append(args, "effect", effect)...)
		if shown {
			b.postState()
		}
	})
}

// openLocationSettings opens the system page that switches location on for
// applications, from the note under a location prompt.
func (b *browserWiring) openLocationSettings() error {
	err := oslocation.OpenSettings()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "action", "open_location_settings"}
	if err != nil {
		b.log.Warn("browser location settings open failed", append(args, "effect", "system_settings_not_shown", "error", err.Error())...)
		return err
	}
	b.log.Info("browser location settings opened", args...)
	return nil
}
