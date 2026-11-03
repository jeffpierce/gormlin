package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/sso"
)

// composeSSO builds the identity authority over the secure_browsing section of
// settings.json and, when SSO is configured (or the section is invalid, which
// fails closed), installs it as the secure browser's reach gate. It runs
// before the browser starts, so the gate is fixed before any tab exists.
func (w *windowStartup) composeSSO(d windowDeps, browser *browserWiring) *sso.Authority {
	vault, vaultErr := openSSOVault(d.cfg.DataRoot)
	authority := sso.New(sso.Config{Store: sso.NewStore(d.homes.Settings, w.log), Vault: vault, VaultError: vaultErr,
		Lifetime: w.ctx, Log: w.log, Open: func(ctx context.Context, url string) error {
			if browser.adapter == nil {
				return errors.New("the browser engine is not available")
			}
			_, err := browser.createTabWith(ctx, url, false, tabCreateOptions{secure: true, cause: "sso_sign_in"})
			return err
		}})
	log := w.log.With(seam.LogKeyModule, string(seam.ModuleSSO))
	policy, err := authority.Policy()
	switch {
	case err != nil:
		browser.secureReach = ssoReach{authority}
		log.Warn("sso: reach gate wired; secure_browsing settings are invalid, so secure tabs reach only nothing until fixed",
			"receipt", true, "error", err.Error())
	case policy.Configured():
		browser.secureReach = ssoReach{authority}
		log.Info("sso: reach gate wired", "receipt", true, "issuer", policy.Issuer())
	default:
		log.Info("sso: not configured; secure tabs are unrestricted", "receipt", true, "reach", "unrestricted",
			"cause", "sso_not_configured")
	}
	authority.Start()
	return authority
}

// ssoReach is the secure tab's reach gate over the identity authority.
type ssoReach struct{ authority *sso.Authority }

func (r ssoReach) AllowSecureNavigation(origin string) (bool, string) {
	d := r.authority.Decide(origin)
	return d.Allowed, d.Cause
}
