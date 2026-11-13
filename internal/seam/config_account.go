package seam

// ConfigAccount is one enrolled account's presentation identity, as the
// configuration authority projects it. Shortname is always populated: the
// operator's own word when they gave one, otherwise the name derived from this
// account's vendor and route kind, with derived collisions separated. So a
// surface that must say WHICH account a model belongs to — the project lead's 2026-09-21
// 15:38 ruling about prefixing a model choice in the chat panel — reads one
// field and never derives its own.
//
// ShortnameExplicit distinguishes "the operator typed this" from "the app worked
// this out", so Admin can show a derived name without claiming the operator
// chose it. Nothing here proves payer identity, allowance or billing.
type ConfigAccount struct {
	AccountID         string `json:"account_id"`
	VendorID          string `json:"vendor_id"`
	Label             string `json:"label"`
	Shortname         string `json:"shortname"`
	ShortnameExplicit bool   `json:"shortname_explicit"`
	Enabled           bool   `json:"enabled"`
	// FullInputWindow is the account's opt-in to the full documented input
	// window past a model's long-context price tier (OpenAI API accounts).
	FullInputWindow bool `json:"full_input_window"`
	// ImageGeneration is the account's opt-in to OpenAI hosted image generation.
	ImageGeneration bool `json:"image_generation"`
}

// AccountShortnameEdit sets or clears one account's explicit shortname. An empty
// Shortname CLEARS it, which returns that account to its derived name rather than
// leaving it nameless. A name another account already answers to is refused with
// a rejected receipt and no revision; the operator keeps the name they had.
type AccountShortnameEdit struct {
	AccountID string `json:"account_id"`
	Shortname string `json:"shortname"`
}
