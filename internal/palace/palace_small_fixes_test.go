package palace

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:521(a) — the unknown-profile fallback receipt says "bootstrap
// continues", so it may only be written once the gate has let the prepared
// function run, not while PrepareBootstrap is still waiting on the gate.
func TestPrepareBootstrapFallbackReceiptWaitsForTheGate(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	store := newBootstrapFixture(t, "test", "rpg_handoff")
	profiles := ProfileRegistry{"rpg": ScopeProfile{Handoff: "rpg_handoff"}}
	svc := NewBootstrapService(store, staticProfiles{registry: profiles}, log)
	_, prepared, err := svc.PrepareBootstrap(context.Background(), seam.PalaceBootstrapRequest{Profile: "nope"}, "test", true, "")
	if err != nil {
		t.Fatalf("PrepareBootstrap: %v", err)
	}
	if strings.Contains(buf.String(), "bootstrap continues") {
		t.Fatalf("fallback receipt claims bootstrap continues before the gate ran: %s", buf.String())
	}
	if _, err := prepared(context.Background()); err != nil {
		t.Fatalf("prepared: %v", err)
	}
	if !strings.Contains(buf.String(), "bootstrap_profile_fallback") || !strings.Contains(buf.String(), "bootstrap continues") {
		t.Fatalf("fallback receipt missing after the gate authorized: %s", buf.String())
	}
}

// gormlin_bugs:521(c) — a clamped similarity limit is reported in the reply's
// limit_adjustment, so the clamp must be logged even with no projection log.
func TestSimilarityLimitClampLogsWithoutProjectionLog(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	svc := &SimilarityService{}
	// An invalid request still reaches the clamp first and is then refused.
	_, _ = svc.neighbors(context.Background(), nil, seam.PalaceSimilarityNeighborsRequest{Limit: 500})
	if !strings.Contains(buf.String(), "palace similarity limit clamped") || !strings.Contains(buf.String(), `"applied_limit":100`) {
		t.Fatalf("clamp left no log line: %q", buf.String())
	}
}
