package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A provider command that changes no route reuses every route generation and
// reserves nothing, so its handoff lists routes and carries no reservation
// receipt. That handoff was refused as ERR-CONFIG-INVALID, which stopped the project lead
// switching image generation on for an account (2026-11-10).
func TestProviderHandoffThatReusesEveryRouteIsValid(t *testing.T) {
	route := ProviderRouteKey{RouteInstanceID: seam.NewOpaqueID(), Generation: 3}
	handoff := ProviderCommandHandoff{AttemptID: seam.NewOpaqueID(), Category: "provider_replacement",
		PriorRoutes: []ProviderRouteKey{route}, NewRoutes: []ProviderRouteKey{route}}
	if err := validateProviderHandoff(handoff); err != nil {
		t.Fatalf("a handoff that reuses its one route was refused: %v", err)
	}
}
