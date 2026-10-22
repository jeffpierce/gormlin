package seam

// Jeff's ruling (2026-10-21 14:25): on the OpenAI API route, a model whose
// pricing has a long-context tier compacts UNDER that tier by default, with an
// explicit per-account opt-in to use the model's full documented input
// window. The opt-in lives on the account in the provider graph (Admin >
// Providers, the account_full_input_window patch, or the watched file's
// providers.desired.accounts[].full_input_window); this file is how one
// accepted request captures it.

// AccountFullInputWindowEdit sets one account's opt-in. Only an OpenAI
// account may turn it on; anything else is a rejected receipt and no revision.
type AccountFullInputWindowEdit struct {
	AccountID       string `json:"account_id"`
	FullInputWindow bool   `json:"full_input_window"`
}

// FullInputWindowFor reports whether the account opted into the full window.
func (s GeneralSettings) FullInputWindowFor(accountID OpaqueID) bool {
	if accountID == "" {
		return false
	}
	for _, id := range s.FullInputWindowAccounts {
		if id == accountID {
			return true
		}
	}
	return false
}

// ApplyAccountWindowPolicy captures the selected account's opt-in into the
// request settings once, beside the other accepted settings, so the meter,
// the keyframe and compaction read the same frozen value for this operation.
func ApplyAccountWindowPolicy(settings *ModelRequestSettings, general GeneralSettings, accountID OpaqueID) {
	if settings == nil {
		return
	}
	settings.FullInputWindow = general.FullInputWindowFor(accountID)
}
