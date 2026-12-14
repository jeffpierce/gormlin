package credentialsource

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A deadline is deadline_exceeded wherever it ends an observation: a caller
// context already past its deadline, and a relay body read the deadline cut
// off after an HTTP 200. A real cancellation stays source_observation_cancelled.
func TestObservationDeadlineIsDeadlineExceeded(t *testing.T) {
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := observationEnded(expired); got != "deadline_exceeded" {
		t.Fatalf("expired context = %q, want deadline_exceeded", got)
	}
	if got := observationEnded(cancelled); got != "source_observation_cancelled" {
		t.Fatalf("cancelled context = %q, want source_observation_cancelled", got)
	}
	_, err := (&OllamaLocalAccountObserver{}).Resolve(expired, credentialauthority.SourceRecord{})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "deadline_exceeded" {
		t.Fatalf("Resolve with an expired context = %v, want cause deadline_exceeded", err)
	}

	release := make(chan struct{})
	defer close(release)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"cloud":`))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	for method, body := range map[string][]byte{http.MethodGet: nil, http.MethodPost: []byte("{}")} {
		ctx, stop := context.WithTimeout(context.Background(), 300*time.Millisecond)
		var reply map[string]any
		err := relayMetadata(ctx, server.Client(), server.URL, method, "/api/status", body, &reply)
		stop()
		if got := relayObservationReason(err); got != "deadline_exceeded" {
			t.Fatalf("%s body read cut off by the deadline = %v (reason %q), want deadline_exceeded", method, err, got)
		}
	}
}
