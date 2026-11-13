package config

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The account hosted-image-generation opt-in (the project lead's 2026-10-21 ruling "B").
// Like the full-input-window opt-in it lives on the account in the desired
// provider graph and is applied through the ordinary configuration command
// path, so Admin, a watched-file edit of providers, and readers of the provider
// graph all see one value. Default off: no image tool is offered and the model
// is told the Admin path. Admission captures it per request
// (seam.ApplyAccountRequestPolicies) from the GeneralSettings projection below.

// applyAccountImageGenerationValue sets one account's opt-in. An unknown
// account is refused, never created; a non-OpenAI account is refused here and
// again by providerconfig validation, with no revision produced.
func applyAccountImageGenerationValue(c Config, edit seam.AccountImageGenerationEdit) (Config, error) {
	if c.Providers == nil {
		return Config{}, invalidPolicy("This profile has no provider accounts to configure.")
	}
	accountID := strings.TrimSpace(edit.AccountID)
	if accountID == "" {
		return Config{}, invalidPolicy("An image generation edit must name one account.")
	}
	state := c.Providers.DeepCopy()
	for i := range state.Desired.Accounts {
		if state.Desired.Accounts[i].ID != accountID {
			continue
		}
		if edit.ImageGeneration && state.Desired.Accounts[i].VendorID != providerconfig.ImageGenerationVendorID {
			return Config{}, invalidPolicy("Image generation applies only to OpenAI API accounts.")
		}
		state.Desired.Accounts[i].ImageGeneration = edit.ImageGeneration
		c.Providers = &state
		return c, nil
	}
	return Config{}, invalidPolicy("That account is not in the current provider configuration.")
}

// imageGenerationAccounts is the GeneralSettings projection admission reads
// atomically with its configuration revision.
func imageGenerationAccounts(c Config) []seam.OpaqueID {
	if c.Providers == nil {
		return nil
	}
	return providerconfig.ImageGenerationAccounts(c.Providers.Desired)
}
