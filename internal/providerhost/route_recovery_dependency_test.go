package providerhost

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestForegroundRecoveryCoalescesUntilSavedExecutableReturns(t *testing.T) {
	ctx := context.Background()
	executable := filepath.Join(t.TempDir(), "codex.exe")
	authority := recoveryAuthority(executable)
	lastFailure := time.Now().UTC().Add(-time.Minute)
	prior := errors.New("saved Codex executable unavailable")
	row := providerruntime.RouteUnavailable{RouteInstanceID: "route-a", AccountID: "account-a",
		RouteTypeID: seam.OpaqueID("RT-OPENAI-SUBSCRIPTION-APPSERVER"), Generation: 4, Cause: "binary_unavailable"}
	r := &routeRecovery{ctx: ctx, authority: authority, log: slog.New(slog.DiscardHandler),
		running: map[string]*recoveryAttempt{}, next: map[string]time.Time{}, backoff: map[string]time.Duration{},
		blocked: map[string]recoveryDependency{"route-a": {path: executable, generation: 4, cause: "binary_unavailable",
			lastFailureAt: lastFailure, failureCount: 1, err: prior}}}

	if err := r.recover(ctx, row); !errors.Is(err, prior) {
		t.Fatalf("unchanged missing dependency error = %v, want retained cause %v", err, prior)
	}
	if r.nextID != 0 {
		t.Fatalf("unchanged missing dependency started %d recovery attempts", r.nextID)
	}
	blocked := r.blocked["route-a"]
	if blocked.coalescedCount != 1 || blocked.failureCount != 1 || blocked.cause != "binary_unavailable" || !blocked.lastFailureAt.Equal(lastFailure) {
		t.Fatalf("coalesced failure state lost its cause/time/count: %+v", blocked)
	}

	if err := os.WriteFile(executable, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !r.recoveryDependencyReady(row, executable) {
		t.Fatal("foreground recovery did not become ready when the exact saved binary returned")
	}
	newPath := filepath.Join(t.TempDir(), "codex-new.exe")
	r.authority = recoveryAuthority(newPath)
	if !r.recoveryDependencyReady(row, executable) {
		t.Fatal("foreground recovery did not immediately accept an explicitly changed saved path")
	}
}

func recoveryAuthority(executable string) *config.Authority {
	settings, _ := json.Marshal(processSettings{SchemaVersion: 1, Installation: &providerconfig.NativeInstallation{Kind: providerconfig.InstallationEntrypoint, Path: executable}})
	return config.NewAuthority(config.Config{Providers: &config.ProviderState{Desired: providerconfig.Desired{
		SchemaVersion: providerconfig.SchemaVersion,
		Routes: []providerconfig.Route{{ID: "route-a", AccountID: "account-a",
			TypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", CredentialID: "credential-a", Enabled: true,
			Settings: settings}},
	}}}, slog.New(slog.DiscardHandler))
}
