package main

import (
	"context"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

// enrolledCredentials is the credential authority the provider host opened,
// for the Project read boundary's list of saved sign-in files. The tool
// registry is built before providers open, so the boundary asks it at each
// decision. A process opens one provider graph at a time; the latest wins.
var enrolledCredentials atomic.Pointer[credentialauthority.Authority]

// enrolledCredentialFiles lists the file locator of every source the
// credential authority holds, without reading any of them. No authority yet
// (legacy providers, or before the host opens) means none are enrolled; an
// authority that cannot answer, such as a closed one, is an error, and the
// boundary then refuses every Project read.
func enrolledCredentialFiles() ([]string, error) {
	authority := enrolledCredentials.Load()
	if authority == nil {
		return nil, nil
	}
	return authority.FileLocators(context.Background())
}
