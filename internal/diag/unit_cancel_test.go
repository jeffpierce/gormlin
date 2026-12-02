package diag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// endCancelled runs one unit under ctx that ends the way the Anthropic adapter
// did when a turn was stopped (gormlin_bugs:547): a wrapped "context canceled"
// with the request possibly sent (effect unknown).
func endCancelled(ctx context.Context, log *slog.Logger) {
	_, u := StartUnit(ctx, log, UnitSpec{Kind: "provider.test.attempt", Module: seam.ModuleMessage})
	err := fmt.Errorf("anthropic: send request: Post %q: %w", "https://example.invalid/v1/messages", context.Canceled)
	u.SetEffect(seam.EffectUnknown)
	u.End(&err)
}

func unitLevel(t *testing.T, sink *captureHandler) (slog.Level, map[string]slog.Value) {
	t.Helper()
	recs := unitRecords(sink)
	if len(recs) != 1 {
		t.Fatalf("unit events = %d, want exactly 1", len(recs))
	}
	return recs[0].Level, flat(recs[0])
}

func fieldText(got map[string]slog.Value) string {
	var b strings.Builder
	for k, v := range got {
		b.WriteString(k + "=" + v.String() + " ")
	}
	return b.String()
}

// A requested cancel is an INFO receipt naming who cancelled.
func TestRequestedCancelIsAnInfoReceiptNamingTheActor(t *testing.T) {
	log, sink := unitLogger(slog.LevelInfo)
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(seam.CancelRequest{Actor: "agent:prime:main", Via: "dag.stop_run", Reason: "the run was stopped"})
	endCancelled(ctx, log)
	level, got := unitLevel(t, sink)
	all := fieldText(got)
	if level != slog.LevelInfo {
		t.Fatalf("requested cancel written at %v, want INFO: %s", level, all)
	}
	wantField(t, got, "outcome", "cancelled")
	if !strings.Contains(all, "cancel_requested_by=agent:prime:main") || !strings.Contains(all, "cancel_via=dag.stop_run") {
		t.Fatalf("receipt does not name the actor: %s", all)
	}
	if !strings.Contains(all, "cancel_requested") || !strings.Contains(all, "cancelled by agent:prime:main via dag.stop_run") {
		t.Fatalf("cause is not the request: %s", all)
	}
}

// A cancel nobody requested keeps its level (WARN: effect unknown) and names
// its cause instead of a bare "context canceled".
func TestUnrequestedCancelStaysLoudAndNamesItsCause(t *testing.T) {
	for name, cancelWith := range map[string]error{
		"parent_failed":  errors.New("parent turn failed: provider rejected the request"),
		"no_cause_given": nil,
	} {
		t.Run(name, func(t *testing.T) {
			log, sink := unitLogger(slog.LevelInfo)
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(cancelWith)
			endCancelled(ctx, log)
			level, got := unitLevel(t, sink)
			all := fieldText(got)
			if level != slog.LevelWarn {
				t.Fatalf("unrequested cancel written at %v, want WARN: %s", level, all)
			}
			if !strings.Contains(all, "cancel_unrequested") || !strings.Contains(all, "cancel_requested=false") {
				t.Fatalf("unrequested cancel does not say so: %s", all)
			}
			want := "no recorded cause"
			if cancelWith != nil {
				want = "parent turn failed"
			}
			if !strings.Contains(all, want) {
				t.Fatalf("cause %q not named: %s", want, all)
			}
		})
	}
}

// A real failure under a cancelled context is still a failure.
func TestFailureUnderARequestedCancelStaysAFailure(t *testing.T) {
	log, sink := unitLogger(slog.LevelInfo)
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(seam.CancelRequest{Actor: seam.CancelActorOperator, Via: "message.cancel"})
	_, u := StartUnit(ctx, log, UnitSpec{Kind: "provider.test.attempt", Module: seam.ModuleMessage})
	err := errors.New("journal write failed")
	u.End(&err)
	if level, got := unitLevel(t, sink); level != slog.LevelError || got["outcome"].String() != "failed" {
		t.Fatalf("a failure became %v %s", level, fieldText(got))
	}
}
