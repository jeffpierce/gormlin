package main

import (
	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) composeOnboardingAPIKey(d windowDeps) seam.OnboardingAPIKey {
	if w.providers == nil || w.providers.Credentials == nil || w.providers.ProtectedMaterial == nil {
		return nil
	}
	return onboardingkey.New(w.ctx, w.surface.Endpoint.PrincipalID, providerhost.NewAPIKeyConnector(d.ledger, d.configAuthority, w.providers, w.surface.Endpoint, w.log))
}
