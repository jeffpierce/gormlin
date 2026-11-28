package openaicompat

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attemptEvents records this adapter's attempt events. The unit listener is
// process-wide, so tests that use it do not run in parallel.
func attemptEvents(t *testing.T) func() []diag.UnitEvent {
	t.Helper()
	var mu sync.Mutex
	var got []diag.UnitEvent
	diag.SetUnitListener(func(ev diag.UnitEvent) {
		if ev.Kind == UnitKindAttempt {
			mu.Lock()
			got = append(got, ev)
			mu.Unlock()
		}
	})
	t.Cleanup(func() { diag.SetUnitListener(nil) })
	return func() []diag.UnitEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]diag.UnitEvent(nil), got...)
	}
}

// One completed attempt writes exactly one record: the canonical event.
func TestCompletedAttemptWritesOneRecord(t *testing.T) {
	events := attemptEvents(t)
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"model":"m","choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`, `data: [DONE]`)
	})
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	if _, _, err := dispatch(a, true, 0); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(logs.String(), "msg="); lines != 1 {
		t.Fatalf("records = %d, want 1:\n%s", lines, logs.String())
	}
	got := events()
	if len(got) != 1 || got[0].Outcome != seam.UnitOutcomeCompleted || got[0].Effect != seam.EffectCommitted || got[0].MustRecord {
		t.Fatalf("events = %+v", got)
	}
}

// The host read the request and answered 401: the effect is observed, not
// none (a sink failure before send is the only none; see review_findings_test).
func TestRejectedAttemptKeepsTypedCauseAndObservedEffect(t *testing.T) {
	events := attemptEvents(t)
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
	})
	a, _ := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	if _, _, err := dispatch(a, true, 0); err == nil {
		t.Fatal("401 accepted")
	}
	got := events()
	if len(got) != 1 {
		t.Fatalf("events = %d", len(got))
	}
	ev := got[0]
	if ev.Outcome != seam.UnitOutcomeFailed || ev.Effect != seam.EffectObserved || !ev.MustRecord ||
		ev.Cause.Code != seam.CodeAuthRejected || ev.Cause.Type != "auth_rejected" || ev.Cause.Phase != seam.PhaseProvider {
		t.Fatalf("event = %s/%s must=%v cause=%+v", ev.Outcome, ev.Effect, ev.MustRecord, ev.Cause)
	}
}

func TestOversizedInputIsARefusal(t *testing.T) {
	events := attemptEvents(t)
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	})
	a, _ := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_, _, _ = dispatch(a, true, 0)
	if got := events(); len(got) != 1 || got[0].Outcome != seam.UnitOutcomeRefused || got[0].Effect != seam.EffectObserved {
		t.Fatalf("events = %+v", got)
	}
}

// A panic inside the attempt still writes its event, and is re-raised.
func TestPanickingSinkStillWritesTheAttempt(t *testing.T) {
	events := attemptEvents(t)
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`, `data: [DONE]`)
	})
	a, _ := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic swallowed")
			}
		}()
		_, _ = a.Dispatch(t.Context(), dispatchRequest(a, true, 0), panicSink{})
	}()
	if got := events(); len(got) != 1 || !got[0].Panicked || got[0].Outcome != seam.UnitOutcomeFailed {
		t.Fatalf("events = %+v", got)
	}
}

type panicSink struct{}

func (panicSink) Emit(seam.StreamEvent) error { panic("sink exploded") }
