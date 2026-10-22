package provider

import (
	"context"
	"errors"
	"strconv"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestClassifyHTTPRetryTransientStatusRoutes(t *testing.T) {
	routes := []string{"RT-OPENAI-API-HTTP", "RT-ANTHROPIC-API-MESSAGES", "RT-GEMINI-API-GENERATE-CONTENT", "RT-OLLAMA-LOCAL-PROXY"}
	statuses := []int{429, 500, 502, 503, 504, 529}
	for _, route := range routes {
		for _, status := range statuses {
			result := seam.DispatchOutcome{Evidence: []seam.Evidence{{
				ProviderStatus: statusText(status), ProviderRequestID: "request-7", RetryAfterMS: int64Pointer(4000),
			}}}
			failure, ok := ClassifyHTTPRetry(seam.BindingCoordinate{RouteTypeID: seam.OpaqueID(route)}, result, errors.New("provider rejected"), false)
			if !ok || failure.Status != status || failure.RequestID != "request-7" || failure.RetryAfterMS == nil || *failure.RetryAfterMS != 4000 {
				t.Fatalf("route %s status %d classified as %+v, retryable=%t", route, status, failure, ok)
			}
		}
	}
}

func TestClassifyHTTPRetryStopsAtOutputAndForOtherFailures(t *testing.T) {
	binding := seam.BindingCoordinate{RouteTypeID: seam.OpaqueID("RT-ANTHROPIC-API-MESSAGES")}
	for _, status := range []int{400, 401, 403, 404, 413, 501, 529} {
		result := seam.DispatchOutcome{Evidence: []seam.Evidence{{ProviderStatus: statusText(status)}}}
		_, ok := ClassifyHTTPRetry(binding, result, errors.New("provider rejected"), status == 529)
		if ok {
			t.Fatalf("status %d with outputStarted=%t was retryable", status, status == 529)
		}
	}
	_, ok := ClassifyHTTPRetry(binding, seam.DispatchOutcome{}, syscall.Errno(10054), false)
	if !ok {
		t.Fatal("connection reset before output was not retryable")
	}
	_, ok = ClassifyHTTPRetry(binding, seam.DispatchOutcome{}, context.DeadlineExceeded, false)
	if ok {
		t.Fatal("context deadline was retryable")
	}
}

func statusText(status int) string { return strconv.Itoa(status) }

func int64Pointer(value int64) *int64 { return &value }
