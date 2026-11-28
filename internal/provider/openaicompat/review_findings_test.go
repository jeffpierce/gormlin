package openaicompat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Synthetic values only: no record may carry the prompt text.
const reviewPrompt = "synthetic-compat-prompt-c51d"

type failingUsage struct{}

func (failingUsage) BeforeEffect(context.Context, seam.UsageEffect) error { return nil }
func (failingUsage) Observe(context.Context, seam.UsageObservation) error {
	return errors.New("usage store write failed (synthetic)")
}

type refusingSink struct{}

func (refusingSink) Emit(seam.StreamEvent) error { return errors.New("sink closed (synthetic)") }

// attemptLine is the attempt's unit.end record as the logger wrote it.
func attemptLine(t *testing.T, logs string) string {
	t.Helper()
	var found string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "msg=unit.end") && strings.Contains(line, "unit_kind="+UnitKindAttempt) {
			if found != "" {
				t.Fatalf("more than one attempt record:\n%s", logs)
			}
			found = line
		}
	}
	if found == "" {
		t.Fatalf("no attempt record:\n%s", logs)
	}
	return found
}

func dispatchWith(a *Adapter, usage seam.UsageObserver, sink seam.StreamSink) error {
	req := dispatchRequest(a, true, 0)
	req.UsageObserver = usage
	_, err := a.Dispatch(context.Background(), req, sink)
	return err
}

// Finding 1: a host's error body can echo the prompt; no record keeps it.
// Finding 4: a usage write that failed beside the rejection stays on the event.
func TestCompatRejectionKeepsUsageFailureWithoutHostText(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"upstream failed on ` + reviewPrompt + `","type":"server_error"}}`))
	})
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, failingUsage{}, &recordingSink{})
	if strings.Contains(logs.String(), reviewPrompt) {
		t.Fatalf("a record kept the host's text:\n%s", logs.String())
	}
	line := attemptLine(t, logs.String())
	mustContain(t, line, "level=ERROR", "outcome=failed", "effect_state=observed",
		`fields.usage_observation_error="usage store write failed (synthetic)"`, "usage_observation_error: usage store write failed (synthetic)")
}

// Finding 4: a safety stop is the host refusing the reply (refused, at INFO),
// and a usage write that failed with it still reaches Recent problems (WARN).
func TestCompatSafetyStopIsRefusedAndKeepsUsageFailure(t *testing.T) {
	reply := func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"choices":[{"delta":{"content":"partial"},"finish_reason":"content_filter"}]}`, `data: [DONE]`)
	}
	a, logs := newAdapter(t, newHost(t, reply), compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, nil, &recordingSink{})
	mustContain(t, attemptLine(t, logs.String()), "level=INFO", "outcome=refused", "effect_state=committed", "cause.type=content_filter")

	a, logs = newAdapter(t, newHost(t, reply), compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, failingUsage{}, &recordingSink{})
	mustContain(t, attemptLine(t, logs.String()), "level=WARN", "outcome=refused",
		"usage_observation_error: usage store write failed (synthetic)")
}

// Finding 5: a sink that refuses message.started before the request is sent
// is effect none with nothing sent, unlike an HTTP rejection (observed).
func TestCompatPresendSinkFailureIsDistinctFromRejection(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	if err := dispatchWith(a, nil, refusingSink{}); err == nil {
		t.Fatal("sink failure accepted")
	}
	if h.count() != 0 {
		t.Fatalf("host saw %d requests; nothing should be sent", h.count())
	}
	mustContain(t, attemptLine(t, logs.String()), "outcome=failed", "effect_state=none", "fields.request_sent=false",
		"cause.type=stream_sink_failed")

	a, logs = newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, nil, &recordingSink{})
	line := attemptLine(t, logs.String())
	mustContain(t, line, "outcome=failed", "effect_state=observed", "cause.type=auth_rejected")
	if strings.Contains(line, "request_sent=false") {
		t.Fatalf("a rejection is recorded as unsent: %s", line)
	}
}
