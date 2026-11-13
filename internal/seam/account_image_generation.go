package seam

// The project lead's ruling (2026-10-21, "B"): OpenAI hosted image generation is an
// explicit per-account opt-in, default off, because OpenAI bills generated
// images separately from the chat model's tokens. Like the full-input-window
// opt-in (account_window_policy.go), it lives on the account in the provider
// graph (Admin > Providers, the account_image_generation patch, or the watched
// file's providers.desired.accounts[].image_generation); this file is how one
// accepted request captures it.

// AccountImageGenerationEdit sets one account's opt-in. Only an OpenAI
// account may turn it on; anything else is a rejected receipt and no revision.
type AccountImageGenerationEdit struct {
	AccountID       string `json:"account_id"`
	ImageGeneration bool   `json:"image_generation"`
}

// ImageGenerationFor reports whether the account opted into hosted image
// generation.
func (s GeneralSettings) ImageGenerationFor(accountID OpaqueID) bool {
	if accountID == "" {
		return false
	}
	for _, id := range s.ImageGenerationAccounts {
		if id == accountID {
			return true
		}
	}
	return false
}

// ApplyAccountRequestPolicies captures every per-account request opt-in for
// the selected account once, at acceptance, beside the other accepted
// settings: the full input window and hosted image generation. Redispatch and
// recovery keep the captured values; a later Admin edit applies to new turns.
func ApplyAccountRequestPolicies(settings *ModelRequestSettings, general GeneralSettings, accountID OpaqueID, windowChoice string) {
	if settings == nil {
		return
	}
	ApplyWindowPolicy(settings, general, accountID, windowChoice)
	settings.ImageGeneration = general.ImageGenerationFor(accountID)
}
