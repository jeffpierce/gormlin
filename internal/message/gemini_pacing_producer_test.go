package message

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/gemini"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type pacingGeminiTransport struct{ body string }

func (r pacingGeminiTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

type pacingGeminiCredential struct{}

func (pacingGeminiCredential) ReferenceID() seam.CredentialReferenceID { return "synthetic" }
func (pacingGeminiCredential) Generation() int64                       { return 1 }
func (pacingGeminiCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (pacingGeminiCredential) Apply(*http.Request) error               { return nil }

type pacingGeminiSink struct{}

func (pacingGeminiSink) Emit(seam.StreamEvent) error { return nil }

// An isolated producer-to-consumer contract fixture, with no socket or real credential.
func TestGeminiActualProducerPacesOuter200(t *testing.T) {
	for _, tc := range []struct {
		code          int
		status, quota string
		paced         bool
	}{
		{429, "RESOURCE_EXHAUSTED", "GenerateRequestsPerMinute", true},
		{503, "UNAVAILABLE", "", true},
		{429, "RESOURCE_EXHAUSTED", "GenerateRequestsPerDay", false},
	} {
		for _, stream := range []bool{false, true} {
			body := fmt.Sprintf(`{"error":{"code":%d,"status":%q,"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"37s"},{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":%q}]}]}}`, tc.code, tc.status, tc.quota)
			if stream {
				body = "data: " + body + "\n\n"
			}
			binding := seam.BindingCoordinate{ModelBindingID: "synthetic", AccountID: "payer", RouteInstanceID: "route", RouteTypeID: gemini.RouteType, VendorModelID: "synthetic-model", ExecutionMode: seam.ExecutionModeOrdinary}
			adapter, err := gemini.NewAdapter(binding, "https://generativelanguage.googleapis.com", &http.Client{Transport: pacingGeminiTransport{body}}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, dispatchErr := adapter.Dispatch(context.Background(), seam.DispatchRequest{Binding: binding, Credential: pacingGeminiCredential{}, StreamID: "synthetic-stream", Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary, Stream: stream}}, pacingGeminiSink{})
			if out.Failure == nil || out.Failure.UnderlyingCause.ProviderStatus != "200" || len(out.Evidence) != 1 || out.Evidence[0].ProviderStatus != "200" {
				t.Fatalf("transport changed: %+v err=%v", out, dispatchErr)
			}
			if strings.Contains(out.Failure.Message, fmt.Sprintf("HTTP %d", tc.code)) || !strings.Contains(out.Failure.Message, fmt.Sprintf("in-band code %d", tc.code)) {
				t.Fatalf("misleading message: %s", out.Failure.Message)
			}
			p := newProviderPacer(0)
			got := p.observeCooldown(providerKey(binding), out, dispatchErr)
			if tc.paced && (got.status != 200 || got.delay != 37*time.Second || got.delaySource != "retry_after") {
				t.Fatalf("lost producer delay: %+v", got)
			}
			if !tc.paced && got.delay != 0 {
				t.Fatalf("daily quota incorrectly paced: %+v", got)
			}
		}
	}
}
