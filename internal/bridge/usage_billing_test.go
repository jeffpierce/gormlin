package bridge

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/billing"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-03: a usage query answered during a clean quit, after the
// configuration authority closed, logged WARN "billing local projection
// unavailable" with only the error's type. Once shutdown began the billing
// read is a shutting-down refusal logged without a WARN; a read error while
// Gormlin runs stays a WARN, and both name the cause text.
func TestBillingReadAfterShutdownBeganIsARefusalNotAWarning(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	lifetime, endLifetime := context.WithCancel(context.Background())
	defer endLifetime()
	var shuttingDown atomic.Bool
	host := billing.NewHost(lifetime, h, func(context.Context) ([]seam.BillingSourceConfig, error) {
		if shuttingDown.Load() {
			endLifetime() // shutdown begins while the read is under way
		}
		return nil, errors.New("configuration authority closed")
	}, nil, nil)
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	start := time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC)
	reply := seam.UsageSummaryReply{WindowStart: start, WindowEnd: start.Add(24 * time.Hour)}
	read := func(want string, warn bool, cause string) {
		t.Helper()
		out.Reset()
		got := usageBilling(context.Background(), host, reply, log)
		line := out.String()
		if got.Reason != want || strings.Contains(line, "level=WARN") != warn || !strings.Contains(line, cause) {
			t.Fatalf("reason %q, log %q; want reason %q, warn %v, cause %q", got.Reason, line, want, warn, cause)
		}
	}
	read("billing_read_unavailable", true, "configuration authority closed")
	shuttingDown.Store(true)
	read(seam.BillingReasonShuttingDown, false, "configuration authority closed")
	read(seam.BillingReasonShuttingDown, false, "context canceled") // arrives after shutdown began
}
