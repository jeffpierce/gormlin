package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/defaultbrowser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// defaultBrowserSection is where the one-time offer's answer is kept in
// settings.json. Whether Gormlin IS the default is never stored; the OS owns that.
const defaultBrowserSection = "default_browser_offer"

type defaultBrowserOffer struct {
	Shown     bool   `json:"shown"`
	Dismissed bool   `json:"dismissed"`
	ShownAt   string `json:"shown_at,omitempty"`
}

// defaultBrowserBridge is Admin's and the Browser stage's view of the standing:
// the OS state read fresh, plus whether the one-time offer is still pending.
type defaultBrowserBridge struct {
	settings *settingsfile.File
	log      *slog.Logger
}

func newDefaultBrowserBridge(settings *settingsfile.File, log *slog.Logger) bridge.DefaultBrowser {
	return defaultBrowserBridge{settings: settings, log: log}
}

func (b defaultBrowserBridge) offer() defaultBrowserOffer {
	var offer defaultBrowserOffer
	if _, err := b.settings.Read(defaultBrowserSection, &offer); err != nil {
		b.log.Warn("default browser offer unreadable", "module", string(seam.ModuleBrowser), "receipt", true,
			"effect", "offer_may_show_again", "error", err.Error())
	}
	return offer
}

func (b defaultBrowserBridge) State(ctx context.Context) seam.DefaultBrowserState {
	state := defaultbrowser.Read(ctx)
	state.OfferPending = !b.offer().Shown
	if !state.Registered {
		state.RegistrationCause = defaultbrowser.RegistrationNote()
		if state.RegistrationCause == "" {
			state.RegistrationCause = "registered_not_observed: Gormlin wrote its registration this launch but the system does not report it"
		}
	}
	return state
}

func (b defaultBrowserBridge) Act(ctx context.Context, action seam.DefaultBrowserAction) seam.DefaultBrowserState {
	outcome, failure := "", ""
	switch action {
	case seam.DefaultBrowserMakeDefault:
		result, err := defaultbrowser.MakeDefault(ctx)
		outcome = result
		if err != nil {
			outcome, failure = "failed", err.Error()
			b.log.Warn("default browser change failed", "module", string(seam.ModuleBrowser), "receipt", true,
				"effect", "default_browser_unchanged", "error", failure)
		} else {
			b.log.Info("default browser change requested", "module", string(seam.ModuleBrowser), "receipt", true, "outcome", outcome)
		}
		b.record(false)
	case seam.DefaultBrowserOfferShown:
		b.record(false)
		outcome = "offer_recorded"
	case seam.DefaultBrowserOfferDismiss:
		b.record(true)
		outcome = "offer_dismissed"
	}
	state := b.State(ctx)
	state.Outcome = outcome
	if failure != "" {
		state.Cause = failure
	}
	return state
}

// record marks the offer as shown (and optionally dismissed). It is monotonic:
// an answered offer never becomes pending again.
func (b defaultBrowserBridge) record(dismissed bool) {
	offer := b.offer()
	if offer.Shown && (offer.Dismissed || !dismissed) {
		return
	}
	offer.Shown = true
	offer.Dismissed = offer.Dismissed || dismissed
	if offer.ShownAt == "" {
		offer.ShownAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := b.settings.Write(defaultBrowserSection, offer); err != nil {
		b.log.Warn("default browser offer not saved", "module", string(seam.ModuleBrowser), "receipt", true,
			"effect", "offer_may_show_again", "error", err.Error())
		return
	}
	b.log.Info("default browser offer recorded", "module", string(seam.ModuleBrowser), "receipt", true,
		"shown", offer.Shown, "dismissed", offer.Dismissed)
}
