package systemone

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// Unrun regression support for the coordinated observation/build batch. Both
// peers are synthetic loopback servers; no real model or provider is contacted.
func TestDecisionCapturesEndpointAcrossLiveEdit(t *testing.T) {
	var moved atomic.Int64
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { moved.Add(1); w.WriteHeader(500) }))
	defer sink.Close()
	var address atomic.Value
	f := &fakeOllama{version: "0.40.4", digest: pinnedHex, vram: -1, status: 200,
		replies: map[string]string{routing.WorkQuestionID: workReply("0.152"), routing.TierQuestionID: remarkTier, routing.EffortQuestionID: effortReply}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			address.Store(sink.URL)
		}
		f.ServeHTTP(w, r)
	}))
	defer server.Close()
	address.Store(server.URL)
	client := New(Config{URL: func(context.Context) string { return address.Load().(string) }})
	verdict, err := client.Decide(context.Background(), routing.StateFromText("synthetic endpoint capture"))
	if err != nil || verdict.Endpoint != server.URL || moved.Load() != 0 || len(f.bodies) != 3 {
		t.Fatalf("decision = %+v, error %v, alternate requests %d, questions %d", verdict, err, moved.Load(), len(f.bodies))
	}
	client.Status(context.Background())
	if moved.Load() == 0 {
		t.Fatal("next operation did not use new endpoint")
	}
}

func TestDecisionRedirectNeverReplaysBodyToAnotherOrigin(t *testing.T) {
	for _, code := range []int{307, 308} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var leaked atomic.Int64
			sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
			defer sink.Close()
			f := &fakeOllama{version: "0.40.4", digest: pinnedHex, vram: -1, status: 200}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/systemone" {
					http.Redirect(w, r, sink.URL, code)
					return
				}
				f.ServeHTTP(w, r)
			}))
			defer server.Close()
			_, err := New(Config{BaseURL: server.URL}).Decide(context.Background(), routing.StateFromText("synthetic redirect body"))
			var failure *routing.DecideError
			if !errors.As(err, &failure) || failure.Cause != routing.DeciderOriginRefused || leaked.Load() != 0 {
				t.Fatalf("error %v, alternate requests %d", err, leaked.Load())
			}
		})
	}
}

func TestConfigurationFailureNeverUsesDefaultEndpoint(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer server.Close()
	client := New(Config{BaseURL: server.URL, Endpoint: func(context.Context) (Endpoint, error) {
		return Endpoint{}, errors.New("synthetic config read failure")
	}})
	status := client.Status(context.Background())
	_, err := client.Decide(context.Background(), routing.StateFromText("synthetic configuration failure"))
	pull := client.StartPull(context.Background())
	if status.Cause != routing.DeciderConfigFailed || err == nil || pull.Cause != routing.DeciderConfigFailed || calls.Load() != 0 {
		t.Fatalf("status %+v, error %v, pull %+v, calls %d", status, err, pull, calls.Load())
	}
}
