package config

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The account full-input-window opt-in (the project lead's 2026-10-21 14:25 ruling). Like
// the shortname, it lives on the account in the desired provider graph and is
// applied through the ordinary configuration command path, so Admin, a
// watched-file edit of providers, and readers of the provider graph all see
// one value. Default off: models with a long-context price tier compact under
// it. Admission captures it per request (seam.ApplyAccountWindowPolicy) from
// the GeneralSettings projection below.

// applyAccountFullInputWindowValue sets one account's opt-in. An unknown
// account is refused, never created; a non-OpenAI account is refused by
// providerconfig validation in validateSnapshot, with no revision produced.
func applyAccountFullInputWindowValue(c Config, edit seam.AccountFullInputWindowEdit) (Config, error) {
	if c.Providers == nil {
		return Config{}, invalidPolicy("This profile has no provider accounts to configure.")
	}
	accountID := strings.TrimSpace(edit.AccountID)
	if accountID == "" {
		return Config{}, invalidPolicy("A full-input-window edit must name one account.")
	}
	state := c.Providers.DeepCopy()
	for i := range state.Desired.Accounts {
		if state.Desired.Accounts[i].ID != accountID {
			continue
		}
		if edit.FullInputWindow && state.Desired.Accounts[i].VendorID != providerconfig.FullInputWindowVendorID {
			return Config{}, invalidPolicy("The full input window option applies only to OpenAI API accounts.")
		}
		state.Desired.Accounts[i].FullInputWindow = edit.FullInputWindow
		c.Providers = &state
		return c, nil
	}
	return Config{}, invalidPolicy("That account is not in the current provider configuration.")
}

// fullInputWindowAccounts is the GeneralSettings projection admission reads
// atomically with its configuration revision.
func fullInputWindowAccounts(c Config) []seam.OpaqueID {
	if c.Providers == nil {
		return nil
	}
	return providerconfig.FullInputWindowAccounts(c.Providers.Desired)
}
