package readhttp

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// captureUnits records every attempt event this package writes while the test
// runs. The listener is process-wide, so these tests do not run in parallel.
func captureUnits(t *testing.T) func() []diag.UnitEvent {
	t.Helper()
	var mu sync.Mutex
	var events []diag.UnitEvent
	diag.SetUnitListener(func(ev diag.UnitEvent) {
		if ev.Kind != UnitKindAttempt {
			return
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	t.Cleanup(func() { diag.SetUnitListener(nil) })
	return func() []diag.UnitEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]diag.UnitEvent(nil), events...)
	}
}

func field(ev diag.UnitEvent, key string) (string, bool) {
	for _, f := range ev.Fields {
		if f.Key == key {
			return f.Value.String(), true
		}
	}
	return "", false
}

func TestEachGetAttemptWritesOneEventOnOneTrace(t *testing.T) {
	events := captureUnits(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.events")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got := events()
	if len(got) != 2 {
		t.Fatalf("events = %d, want one per attempt (2): %+v", len(got), got)
	}
	first, last := got[0], got[1]
	if first.Outcome != seam.UnitOutcomeSuperseded || first.Effect != seam.EffectObserved || first.Cause.Type != "retryable_status" {
		t.Fatalf("retried attempt = %s/%s cause=%+v", first.Outcome, first.Effect, first.Cause)
	}
	if last.Outcome != seam.UnitOutcomeCompleted || last.Effect != seam.EffectObserved || !last.Cause.IsZero() {
		t.Fatalf("answered attempt = %s/%s cause=%+v", last.Outcome, last.Effect, last.Cause)
	}
	if status, _ := field(last, "status"); status != "200" {
		t.Fatalf("status field = %q", status)
	}
	if first.TraceID == "" || first.TraceID != last.TraceID || first.UnitID == last.UnitID {
		t.Fatalf("attempts not on one trace: %q %q", first.TraceID, last.TraceID)
	}
	// A retried attempt is INFO written at every level with its cause and
	// will_retry=true, never a Recent problems row.
	if retry, _ := field(first, "will_retry"); !first.MustRecord || first.Level != slog.LevelInfo || retry != "true" {
		t.Fatalf("retried attempt: must=%v level=%s will_retry=%q", first.MustRecord, first.Level, retry)
	}
	// Answered after a retried failure: the retried cause is written at every
	// level (durable INFO), still never a Recent problems row.
	if !last.Durable || !last.MustRecord || last.Level != slog.LevelInfo {
		t.Fatalf("answered attempt after a retry: durable=%v must=%v level=%s", last.Durable, last.MustRecord, last.Level)
	}
	if cause, _ := field(last, "retried_cause"); !strings.HasPrefix(cause, "retryable_status: HTTP 503") {
		t.Fatalf("retried_cause = %q, want the first attempt's cause", cause)
	}
}

func TestGetAttemptIsAChildOfTheCallersUnit(t *testing.T) {
	events := captureUnits(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	ctx, parent := diag.StartUnit(context.Background(), nil, diag.UnitSpec{Kind: "test.parent"})
	resp, err := Do(server.Client(), getRequest(t, ctx, server.URL), "test.child")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got := events()
	if len(got) != 1 || got[0].TraceID != parent.TraceID() || got[0].ParentUnitID != parent.UnitID() {
		t.Fatalf("child attempt = %+v, parent trace %s unit %s", got, parent.TraceID(), parent.UnitID())
	}
}

func TestRefusedConnectionKeepsItsCauseAndNoEffect(t *testing.T) {
	events := captureUnits(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	address := server.URL
	server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := Do(http.DefaultClient, getRequest(t, ctx, address), "test.refused"); err == nil {
		t.Fatal("closed server answered")
	}
	got := events()
	if len(got) == 0 {
		t.Fatal("no attempt event")
	}
	last := got[len(got)-1]
	// Typed facts, not Unix wording: Windows words the same refusal differently.
	chain := strings.Join(last.Cause.Chain, " ")
	if last.Outcome != seam.UnitOutcomeFailed || last.Effect != seam.EffectNone || !last.MustRecord ||
		last.Cause.Type != "transport_connection_refused" || last.Cause.Phase != seam.PhaseTransport ||
		!strings.Contains(chain, "op=dial") || !strings.Contains(chain, "net=tcp") || !strings.Contains(chain, "errno=") {
		t.Fatalf("refused attempt = %s/%s must=%v cause=%+v", last.Outcome, last.Effect, last.MustRecord, last.Cause)
	}
}
