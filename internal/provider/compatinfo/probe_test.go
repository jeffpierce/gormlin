package compatinfo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
)

func TestAccountInfo(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/key" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"label":"sk-or-v1-abc...xyz","limit":10.5,"limit_remaining":4.25,"usage":6.25,
 "usage_daily":0.5,"usage_weekly":2,"usage_monthly":6.25,"is_free_tier":false}}`))
	})
	st, err := AccountInfo(context.Background(), srv.Client(), settingsFor(srv, "openrouter", "listing"), fakeCred{})
	if err != nil || *st.Limit != 10.5 || *st.LimitRemaining != 4.25 || *st.UsageMonthly != 6.25 ||
		st.IsFreeTier == nil || *st.IsFreeTier || st.ObservedAt.IsZero() {
		t.Fatalf("account: %v %+v", err, st)
	}
	_, err = AccountInfo(context.Background(), srv.Client(), settingsFor(srv, "fireworks", "unpriced"), fakeCred{})
	if !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("other hosts: %v", err)
	}
	denied := serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	_, err = AccountInfo(context.Background(), denied.Client(), settingsFor(denied, "openrouter", "listing"), fakeCred{})
	var typedErr *onboardingkey.Error
	if !errors.As(err, &typedErr) || typedErr.Cause != CauseCredentialRejected {
		t.Fatalf("401: %v", err)
	}
}

// chatHost builds a fake host. accept names the one token-limit key it honours;
// the other draws the documented 400 naming the key.
type chatHost struct {
	accept   string
	noTools  bool
	sse      string
	listCode int
	seen     []string
}

func (c *chatHost) handler(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/models":
		if c.listCode != 0 {
			w.WriteHeader(c.listCode)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
	case "/chat/completions":
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		so, _ := body["stream_options"].(map[string]any)
		if body["stream"] != true || so["include_usage"] != true || body["tools"] == nil {
			http.Error(w, `{"error":"probe shape"}`, 400)
			return
		}
		for _, k := range []string{"max_tokens", "max_completion_tokens"} {
			if _, ok := body[k]; ok {
				c.seen = append(c.seen, k)
				if k != c.accept {
					http.Error(w, fmt.Sprintf(`{"error":{"message":"Unsupported parameter: '%s'"}}`, k), 400)
					return
				}
			}
		}
		if c.noTools {
			http.Error(w, `{"error":{"message":"tools are not supported for this model"}}`, 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(c.sse))
	default:
		http.NotFound(w, r)
	}
}

const plainSSE = `data: {"choices":[{"delta":{"role":"assistant","content":"ok"}}]}

data: {"choices":[{"delta":{},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}

data: [DONE]

`

const reasoningSSE = `: keepalive
data: {"choices":[{"delta":{"reasoning":"thinking...","content":null}}]}

data: {"choices":[{"delta":{"content":"ok"}}]}

data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":9,"total_tokens":14}}

data: [DONE]

`

func runProbe(t *testing.T, h *chatHost, kind string, prior compatdialect.Dialect) (ProbeResult, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(h.handler))
	t.Cleanup(srv.Close)
	s := settingsFor(srv, kind, "unpriced")
	s.Dialect = prior.Normalize()
	return Probe(context.Background(), srv.Client(), s, fakeCred{}, "m1")
}

func TestProbeMaxCompletionTokensHost(t *testing.T) {
	h := &chatHost{accept: "max_completion_tokens", sse: plainSSE}
	res, err := runProbe(t, h, "custom", compatdialect.Dialect{})
	if err != nil {
		t.Fatal(err)
	}
	d := res.Dialect
	if !d.TokenLimitParam.Is("max_completion_tokens") || d.ToolCalling.Known() || !d.ModelListing.Is("supported") ||
		!d.StreamUsage.Is("include_usage") || d.ReasoningField.State != compatdialect.Unknown || res.ModelCount != 2 {
		t.Fatalf("dialect: %+v count=%d", d, res.ModelCount)
	}
	if len(h.seen) != 1 || len(res.Steps) != 2 || !res.Steps[0].OK || !res.Steps[1].OK {
		t.Fatalf("steps %+v seen %v", res.Steps, h.seen)
	}
	if d.RequireParameters.State != compatdialect.Unknown {
		t.Fatalf("unobserved field must stay unknown: %+v", d.RequireParameters)
	}
	if len(res.Attempts) != 1 || res.Attempts[0].ToolResult != "accepted_request" || !res.Attempts[0].StreamComplete {
		t.Fatalf("exact model observation missing: %+v", res.Attempts)
	}
}

func TestProbeMaxTokensOnlyHostRetriesOnce(t *testing.T) {
	h := &chatHost{accept: "max_tokens", sse: plainSSE}
	res, err := runProbe(t, h, "custom", compatdialect.Dialect{})
	if err != nil || !res.Dialect.TokenLimitParam.Is("max_tokens") {
		t.Fatalf("%v %+v", err, res.Dialect)
	}
	if strings.Join(h.seen, ",") != "max_completion_tokens,max_tokens" {
		t.Fatalf("attempts: %v", h.seen)
	}
}

func TestProbeToolsRejected(t *testing.T) {
	h := &chatHost{accept: "max_completion_tokens", noTools: true}
	res, err := runProbe(t, h, "custom", compatdialect.Dialect{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Dialect.ToolCalling.Known() || res.Dialect.TokenLimitParam.Known() || res.Steps[1].OK {
		t.Fatalf("tools rejected: %+v steps=%+v", res.Dialect, res.Steps)
	}
}

func TestProbeReasoningAndDisagreement(t *testing.T) {
	h := &chatHost{accept: "max_completion_tokens", sse: reasoningSSE}
	prior := compatdialect.Dialect{ReasoningField: compatdialect.Declare("reasoning_content"), ModelListing: compatdialect.Declare("supported")}
	res, err := runProbe(t, h, "openrouter", prior)
	if err != nil || !res.Dialect.ReasoningField.Is("reasoning") {
		t.Fatalf("%v %+v", err, res.Dialect)
	}
	if !res.Merged.ReasoningField.Is("reasoning") || res.Merged.ReasoningField.State != compatdialect.Observed {
		t.Fatalf("merged: %+v", res.Merged.ReasoningField)
	}
	var found bool
	for _, c := range res.Changes {
		if c.Name == compatdialect.FieldReasoningField {
			found = c.Disagreement && c.Previous.Value == "reasoning_content" && c.New.Value == "reasoning"
		}
		if c.Name == compatdialect.FieldModelListing && c.Disagreement {
			t.Fatalf("same value must not disagree: %+v", c)
		}
	}
	if !found {
		t.Fatalf("declared-vs-observed change missing: %+v", res.Changes)
	}
}

func TestProbeUsageAbsentAndListing404(t *testing.T) {
	h := &chatHost{accept: "max_completion_tokens", listCode: 404,
		sse: "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"}
	res, err := runProbe(t, h, "custom", compatdialect.Dialect{})
	if err != nil || !res.Dialect.StreamUsage.Is("absent") || !res.Dialect.ModelListing.Is("unsupported") {
		t.Fatalf("%v %+v", err, res.Dialect)
	}
	if res.Steps[0].OK || res.Steps[0].Cause != "listing_not_supported" || !res.Steps[1].OK {
		t.Fatalf("steps: %+v", res.Steps)
	}
}

func TestProbeCredentialRejectedAborts(t *testing.T) {
	h := &chatHost{listCode: 401}
	res, err := runProbe(t, h, "custom", compatdialect.Dialect{})
	var typedErr *onboardingkey.Error
	if !errors.As(err, &typedErr) || typedErr.Cause != CauseCredentialRejected {
		t.Fatalf("want credential_rejected, got %v", err)
	}
	if len(res.Steps) != 1 || res.Dialect.ModelListing.Known() || len(h.seen) != 0 {
		t.Fatalf("abort must stop before chat: %+v", res)
	}
}
