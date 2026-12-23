package message

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openaicompat"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type summaryUsage struct{ samplingUsage }

func (*summaryUsage) MarkDispatched(context.Context, seam.OpaqueID, time.Time) error { return nil }

type summaryHost struct {
	sizes    []int64
	refusals int
}

func (h *summaryHost) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	h.sizes = append(h.sizes, req.ContentLength)
	status, kind, body := 200, "text/event-stream", `data: {"choices":[{"index":0,"delta":{"content":"REQUESTS: continue"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n"
	if len(h.sizes) <= h.refusals {
		status, kind, body = 400, "application/json", `{"error":{"code":"context_length_exceeded","message":"too long"}}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func compactCompat(t *testing.T, refusals int) (string, []int64, string, error) {
	t.Helper()
	host := &summaryHost{refusals: refusals}
	var logs bytes.Buffer
	a := samplingAuthority(&samplingUsage{})
	a.usageStore = &summaryUsage{}
	a.log = slog.New(slog.NewTextHandler(&logs, nil))
	outer := joinOuter()
	outer.Binding.RouteTypeID = providerconfig.RouteTypeOpenAICompatHTTP
	outer.Command.ModelBindingID = outer.Binding.ModelBindingID
	outer.Credential = pacingGeminiCredential{}
	settings := providerconfig.CompatSettings{SchemaVersion: providerconfig.SchemaVersion, BaseURL: "https://test.invalid/v1", DisplayName: "Test", HostKind: compatdialect.KindCustom, PriceSource: compatdialect.PriceUnpriced}
	adapter, err := openaicompat.NewAdapter(outer.Binding, settings, &http.Client{Transport: host}, nil, a.log)
	if err != nil {
		t.Fatal(err)
	}
	job := samplingTurnJob(adapter)
	job.cmd = outer.Command
	job.binding = outer.Binding
	job.policyOuterRequest = &outer
	job.policyStream = &sequencedSink{op: job.op}
	plan, err := contextplan.Prepare(outer, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	budget := resumeTestBudget
	budget.Window = 8192
	budget.ProviderWindow = 8192
	budget.PreparationWindow = 8192
	budget.FinalFitLimit = 4096
	summary, _, _, err := a.summarizeContextSource(context.Background(), job, adapter, outer, plan, nil, budget, 2048, 0, nil, nil, false)
	return summary, host.sizes, logs.String(), err
}
func TestCompatSummaryCut(t *testing.T) {
	summary, sizes, logs, err := compactCompat(t, 1)
	if err != nil || summary != "REQUESTS: continue" || len(sizes) < 2 || sizes[1] >= sizes[0] || strings.Count(logs, "message: context summary request cut") != 1 {
		t.Fatalf("err=%v sizes=%v logs=%s", err, sizes, logs)
	}
}

func TestCompatSummaryCutSeverity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		refusals int
		final    bool
	}{{"recovered", 1, false}, {"exhausted", 10, true}} {
		t.Run(tc.name, func(t *testing.T) {
			_, sizes, logs, err := compactCompat(t, tc.refusals)
			var superseded, failures int
			for line := range strings.SplitSeq(logs, "\n") {
				if strings.Contains(line, "outcome=superseded") && strings.Contains(line, "level=INFO") {
					superseded++
				}
				if strings.Contains(line, "level=ERROR") {
					failures++
				}
			}
			cuts := strings.Count(logs, "message: context summary request cut")
			if superseded != 2*cuts || tc.final && failures != 2 {
				t.Errorf("cuts=%d superseded at INFO=%d final errors=%d", cuts, superseded, failures)
			}
			if (err != nil) != tc.final || len(sizes) < 2 || strings.Contains(logs, "level=ERROR") != tc.final || !strings.Contains(logs, "level=INFO msg=\"message: context summary request cut\"") {
				t.Fatalf("err=%v calls=%d logs=%s", err, len(sizes), logs)
			}
		})
	}
}
