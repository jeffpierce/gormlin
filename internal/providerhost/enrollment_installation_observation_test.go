package providerhost

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// This bounded observation exercises the production enrollment serializer and
// discovery reader against one isolated wrapper that retargets after enrollment.
func TestEnrollmentRetainsWrapperAndDiscoveryResolvesItsCurrentExecutable(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the wrapper fixture uses a Windows cmd locator")
	}
	root := t.TempDir()
	wrapper := filepath.Join(root, "npm", "codex.cmd")
	// The wrapper's payload is a Codex executable in a version folder.
	first := filepath.Join(root, "versions", "first", "codex.exe")
	second := filepath.Join(root, "versions", "second", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{first, second} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("MZ"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	selection := providerconfig.NativeInstallation{Kind: providerconfig.InstallationEntrypoint, Path: wrapper}
	writeWrapper(t, wrapper, first)
	resolved := resolveCodexInstallation(selection, slog.Default(), "enrollment-observation")
	if resolved.Path != first {
		t.Fatalf("enrollment resolved %q, want %q", resolved.Path, first)
	}
	route, ok := enrollmentRouteForRequest(seam.ProviderEnrollment{RouteTypeID: providerconfig.RouteTypeOpenAISubscriptionAppServer})
	if !ok {
		t.Fatal("Codex subscription route policy unavailable")
	}
	desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	request := seam.ProviderEnrollment{ExecutionMode: seam.ExecutionModeNativeAgent,
		RouteTypeID: providerconfig.RouteTypeOpenAISubscriptionAppServer, BaseURL: "https://api.openai.com/v1",
		AccountID: "account", BillingLaneID: "payer", RouteInstanceID: "route",
		CredentialReferenceID: "credential", CredentialSourceID: "source", AccountLabel: "Codex",
		AccountPurpose: "work", BillingLaneLabel: "subscription", RouteLabel: "Codex"}
	if err := appendRouteEnrollmentEntities(&desired, route, request, resolved.Path, resolved.Installation); err != nil {
		t.Fatalf("production route enrollment serialization: %v", err)
	}
	var saved providerconfig.ProcessSettings
	if err := json.Unmarshal(desired.Routes[0].Settings, &saved); err != nil {
		t.Fatal(err)
	}
	stored, err := saved.SelectedInstallation()
	if err != nil || stored != selection {
		t.Fatalf("saved route selection = %+v, error %v; want stable locator %+v", stored, err, selection)
	}
	settings, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	authority := config.NewAuthority(config.Config{Providers: &config.ProviderState{Desired: providerconfig.Desired{Routes: []providerconfig.Route{{
		ID: "route", TypeID: providerconfig.RouteTypeOpenAISubscriptionAppServer, Enabled: true, Settings: settings,
	}}}}}, slog.Default())
	discoverer := NewCredentialDiscovery(authority, nil, slog.Default())
	row := discoverer.codexRow(context.Background(), "discovery-first-version")
	if row.Endpoint != first || row.InstallationPath != wrapper || row.State != seam.CredentialSourceFound {
		t.Fatalf("first discovery row = %+v; want executable %q and locator %q", row, first, wrapper)
	}
	writeWrapper(t, wrapper, second)
	row = discoverer.codexRow(context.Background(), "discovery-updated-version")
	if row.Endpoint != second || row.InstallationPath != wrapper || row.State != seam.CredentialSourceFound {
		t.Fatalf("updated discovery row = %+v; want executable %q and same locator %q", row, second, wrapper)
	}
}
