package providermodels

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestHandlerKeepsRouteProvenanceInLogs(t *testing.T) {
	desired := providerconfig.Desired{
		Accounts: []providerconfig.Account{{ID: "account", VendorID: "vendor", Enabled: true}},
		Routes:   []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: "type", Enabled: true}},
	}
	cfg := Config{
		Providers: inventoryConfig{config.Snapshot{Config: config.Config{Providers: &config.ProviderState{Desired: desired}}}},
		Inventory: retainedInventory{},
	}
	var logs strings.Builder
	cfg.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	result, err := Handler(cfg)(context.Background(), tools.ToolCall{Arguments: []byte(`{"action":"list"}`)})
	if err != nil || result.IsError {
		t.Fatalf("provider model list: %+v %v", result, err)
	}
	for _, field := range []string{`"configuration_revision"`, `"route_generation"`, `"observation_provenance"`, `"observed_at"`, `"observation_id"`} {
		if strings.Contains(result.Content, field) {
			t.Errorf("agent result includes host provenance %s: %s", field, result.Content)
		}
	}
	for _, field := range []string{`"configuration_revision"`, `"route_generation"`, `"observation_provenance"`, `"observed_at"`, `"observation_id"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("host log lost %s: %s", field, logs.String())
		}
	}
	if !strings.Contains(result.Content, string(seam.OpaqueID("route"))) {
		t.Fatalf("actionable route identity was removed: %s", result.Content)
	}
}
