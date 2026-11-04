package main

import "github.com/jeffpierce/gormlin/internal/sso"

// openSSOVault is the sealed file (internal/sealedfile, "sso-refresh") that
// holds the SSO refresh token under the data root; it creates nothing until
// the first sign-in.
func openSSOVault(dataRoot string) sso.Vault {
	return sso.SealedVault(dataRoot)
}
