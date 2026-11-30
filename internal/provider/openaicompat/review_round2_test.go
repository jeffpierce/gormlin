package openaicompat

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
)

// Re-review (high): a host's error code, type and parameter reach the event,
// the cause and the typed error's message only as documented values. Checked
// in the record the logger wrote.
func TestCompatHostCodesAndParametersAreKnownValuesOnly(t *testing.T) {
	const private = "synthetic_private_c51d"
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad","type":"type_` + private + `","code":"code_` + private + `","param":"param_` + private + `"}}`))
	})
	a, logs := newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, nil, &recordingSink{})
	if strings.Contains(logs.String(), private) {
		t.Fatalf("a record kept a host-worded code, type or parameter:\n%s", logs.String())
	}
	mustContain(t, attemptLine(t, logs.String()), "fields.host_error.parameter=unrecognized",
		"fields.host_error.code=unrecognized", "fields.host_error.type=unrecognized", "cause.type=unrecognized",
		`cause.detail="Custom rejected a request parameter Gormlin does not recognize (HTTP 400)."`)

	h = newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad","type":"invalid_request_error","code":"invalid_value","param":"messages.3.content"}}`))
	})
	a, logs = newAdapter(t, h, compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, nil, &recordingSink{})
	line := attemptLine(t, logs.String())
	mustContain(t, line, "fields.host_error.parameter=messages", "fields.host_error.code=invalid_value",
		"cause.type=invalid_request_error", "reason=rejected_parameter:messages")
	if strings.Contains(line, "messages.3") {
		t.Fatalf("the parameter path below the documented field was kept:\n%s", line)
	}
}

// Re-review (medium): a usage write that failed after a completed reply, with
// no provider cause set, is the attempt's cause rather than dropped by the
// joined error.
func TestCompatUsageFailureAfterCompletedReplyIsTheCause(t *testing.T) {
	reply := func(w http.ResponseWriter, r *http.Request) {
		sse(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`, `data: [DONE]`)
	}
	a, logs := newAdapter(t, newHost(t, reply), compatdialect.KindCustom, "Custom", "m", compatdialect.Dialect{}, false)
	_ = dispatchWith(a, failingUsage{}, &recordingSink{})
	mustContain(t, attemptLine(t, logs.String()), "cause.source=provider.usage", "cause.type=usage_write_failed",
		"usage_observation_error=usage store write failed (synthetic)", "operator_actionable=true")
}
