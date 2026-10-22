package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func openProviderFingerprintKey(_ context.Context, _ *config.Authority, _ config.Snapshot, _ *ledger.Ledger, _ bool) (credentialauthority.FingerprintKeyProvider, error) {
	return credentialauthority.UnprotectedFingerprintProvider{}, nil
}
