package usage

import (
	"testing"
	"time"
)

func TestProviderRouteAttemptMatchesAcrossRouteGenerationOnly(t *testing.T) {
	coordinate := ProviderRouteAttemptCoordinate{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", RouteGeneration: 8,
		CredentialReferenceID: "credential", CredentialGeneration: 5,
	}
	raw := `{"attribution":{"operation_id":"operation","credential_reference_id":"credential","credential_generation":5,"selected_binding":{"account_id":"account","route_instance_id":"route","route_type_id":"route-type","route_generation":3}},"dispatched_at":"2026-10-22T10:00:00Z","finished_at":"2026-10-22T10:00:01Z","outcome":"completed"}`
	attempt, err := decodeProviderRouteAttempt("attempt", raw, coordinate)
	if err != nil || attempt == nil || attempt.RouteGeneration != 3 || !attempt.FinishedAt.Equal(time.Date(2026, 10, 22, 10, 0, 1, 0, time.UTC)) {
		t.Fatalf("same credential generation did not carry across route generations: attempt=%+v err=%v", attempt, err)
	}
	wrongCredentialRaw := `{"attribution":{"operation_id":"operation","credential_reference_id":"credential","credential_generation":6,"selected_binding":{"account_id":"account","route_instance_id":"route","route_type_id":"route-type","route_generation":3}},"dispatched_at":"2026-10-22T10:00:00Z","finished_at":"2026-10-22T10:00:01Z","outcome":"completed"}`
	if attempt, err := decodeProviderRouteAttempt("attempt-new-credential", wrongCredentialRaw, coordinate); err != nil || attempt != nil {
		t.Fatalf("different credential generation reused route evidence: attempt=%+v err=%v", attempt, err)
	}
}
