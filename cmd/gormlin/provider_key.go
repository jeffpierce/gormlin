package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

func openProviderFingerprintKey(_ context.Context, _ *config.Authority, _ config.Snapshot, _ bool) (credentialauthority.FingerprintKeyProvider, error) {
	return credentialauthority.UnprotectedFingerprintProvider{}, nil
}
