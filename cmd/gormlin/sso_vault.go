package main

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/sso"
)

// openSSOVault opens the sealed file that holds the SSO refresh token.
//
// INTERIM until st-jar's internal/sealedfile merges into this branch: no vault,
// so a session lasts only while Gormlin runs and nothing is written in plain
// text. After the merge this becomes sealedfile.Open(dataRoot, "sso-refresh").
func openSSOVault(dataRoot string) (sso.Vault, error) {
	_ = dataRoot
	return nil, errors.New("sealed storage (internal/sealedfile) is not in this build yet")
}
