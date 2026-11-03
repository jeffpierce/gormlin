package main

import "github.com/jeffpierce/gormlin/internal/sso"

// openSSOVault opens the sealed file (internal/sealedfile, "sso-refresh") that
// holds the SSO refresh token under the data root.
func openSSOVault(dataRoot string) (sso.Vault, error) {
	return sso.OpenSealedVault(dataRoot)
}
