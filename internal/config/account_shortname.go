package config

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The account shortname edit and its read-back projection. One authority owns
// this value: it lives on the account in the desired provider graph, it is
// applied through the ordinary configuration command path (expected revision,
// receipt, live apply), and every surface reads its effective value from the
// projection below rather than deriving a name of its own.

// projectAccounts is the ConfigView account shape. Shortname is always the
// EFFECTIVE name — the operator's own when they gave one, the derived one
// otherwise — so a consumer that must prefix a model choice with its account
// never has to decide what an empty field means.
func projectAccounts(c Config) []seam.ConfigAccount {
	if c.Providers == nil {
		return []seam.ConfigAccount{}
	}
	desired := c.Providers.Desired
	effective := providerconfig.AccountShortnames(desired)
	accounts := make([]seam.ConfigAccount, 0, len(desired.Accounts))
	for _, account := range desired.Accounts {
		accounts = append(accounts, seam.ConfigAccount{AccountID: account.ID, VendorID: account.VendorID,
			Label: account.Label, Shortname: effective[account.ID],
			ShortnameExplicit: strings.TrimSpace(account.Shortname) != "", Enabled: account.Enabled,
			FullInputWindow: account.FullInputWindow, ImageGeneration: account.ImageGeneration})
	}
	return accounts
}

// applyAccountShortnamePatch sets or clears one account's explicit shortname.
// An account this graph does not hold is a refusal, never a created account: this
// patch renames, it does not enroll. A name another account already answers to is
// refused by validateSnapshot through providerconfig's validation, so the
// operator keeps the name they had and no revision is produced.
func applyAccountShortnameValue(c Config, edit seam.AccountShortnameEdit) (Config, error) {
	if c.Providers == nil {
		return Config{}, invalidPolicy("This profile has no provider accounts to name.")
	}
	accountID := strings.TrimSpace(edit.AccountID)
	if accountID == "" {
		return Config{}, invalidPolicy("An account shortname edit must name one account.")
	}
	name := strings.TrimSpace(edit.Shortname)
	if len(name) > providerconfig.MaxShortnameBytes {
		return Config{}, invalidPolicy("An account shortname is too long to prefix a model choice.")
	}
	state := c.Providers.DeepCopy()
	found := false
	for i := range state.Desired.Accounts {
		if state.Desired.Accounts[i].ID != accountID {
			continue
		}
		// An empty name CLEARS the explicit value and returns this account to its
		// derived name. It never leaves the account without one.
		state.Desired.Accounts[i].Shortname = name
		found = true
		break
	}
	if !found {
		return Config{}, invalidPolicy("That account is not in the current provider configuration.")
	}
	c.Providers = &state
	return c, nil
}
