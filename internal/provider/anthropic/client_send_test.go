package anthropic

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestAmbiguousSendErrorNeverReplaysPaidPost(t *testing.T) {
	for _, withObserver := range []bool{false, true} {
		name := "without observer"
		if withObserver {
			name = "with observer"
		}
		t.Run(name, func(t *testing.T) {
			calls, prepared := 0, 0
			client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.Method != http.MethodPost || request.URL.Path != messagesPath {
					t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
				}
				return nil, errors.New("connection reset after possible delivery")
			})}
			var beforeEffect func(context.Context) error
			if withObserver {
				beforeEffect = func(context.Context) error { prepared++; return nil }
			}
			_, err := newTransport(client, "https://example.test").send(context.Background(), []byte(`{}`),
				discoveryCredential{token: "test"}, beforeEffect, "", nil)
			if err == nil || calls != 1 {
				t.Fatalf("ambiguous send must return after exactly one POST: calls=%d err=%v", calls, err)
			}
			if withObserver && prepared != 1 {
				t.Fatalf("effect observer called %d times, want 1", prepared)
			}
		})
	}
}
