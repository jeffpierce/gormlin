package mcpclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// heldTransport answers each request with the status it is given, holding the
// answer until the test lets it go, so the test decides the order in which
// answers reach the observer.
type heldTransport struct{}

func (heldTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	held := request.Context().Value(heldAnswerKey{}).(*heldAnswer)
	<-held.release
	return &http.Response{StatusCode: held.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
}

type heldAnswerKey struct{}
type heldAnswer struct {
	status  int
	release chan struct{}
}

// sendHeld starts a POST through the session's own observing transport and
// returns a function that lets its answer arrive and waits until the
// transport has observed it.
func sendHeld(t *testing.T, observer *rawObserver, endpoint string, status int) (answer func()) {
	t.Helper()
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	transport := &observedRoundTripper{base: heldTransport{}, observer: observer, boundary: &httpOriginBoundary{endpoint: parsed}}
	held := &heldAnswer{status: status, release: make(chan struct{})}
	request, err := http.NewRequestWithContext(context.WithValue(context.Background(), heldAnswerKey{}, held), http.MethodPost, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	started := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		response, err := transport.RoundTrip(request)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	<-started
	return func() { close(held.release); <-done }
}

// Dot on #80 (second pass): a 2xx for a request that was already in flight
// when the server refused authentication says nothing about authentication
// recovering. The SDK cleans the failed connection up before it cancels such
// requests, so their answers can land after the refusal and before the
// session ends. The refusal stays the cause of the end, and the server's final
// status is auth_required. A request sent after the refusal that succeeds is
// still evidence that authentication recovered.
func TestInFlightSuccessDoesNotUndoTheRefusalThatEndedTheSession(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusAccepted} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			rig := newEventRig(t, 0, nil)
			rig.manager.mu.Lock()
			entry := rig.manager.servers["fixture"]
			session := entry.current
			rig.manager.mu.Unlock()
			if session == nil || session.observer == nil {
				t.Fatal("fixture is not connected")
			}

			inFlight := sendHeld(t, session.observer, rig.server.URL, status)
			refusal := sendHeld(t, session.observer, rig.server.URL, http.StatusUnauthorized)
			refusal()
			inFlight()

			if !session.observer.authenticationRefused() {
				t.Fatal("an answer to a request sent before the refusal undid it")
			}
			rig.manager.sessionEnded(entry, session, errors.New(`sending "tools/call": Unauthorized`))
			states, err := rig.manager.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(states) != 1 || states[0].State != "auth_required" || states[0].Cause != authRequiredMessage {
				t.Fatalf("final status = %+v, want auth_required with the operator-facing cause", states)
			}
		})
	}
}

func TestSuccessSentAfterTheRefusalStillShowsAuthenticationRecovered(t *testing.T) {
	rig := newEventRig(t, 0, nil)
	rig.manager.mu.Lock()
	session := rig.manager.servers["fixture"].current
	rig.manager.mu.Unlock()
	if session == nil || session.observer == nil {
		t.Fatal("fixture is not connected")
	}
	sendHeld(t, session.observer, rig.server.URL, http.StatusUnauthorized)()
	if !session.observer.authenticationRefused() {
		t.Fatal("the refusal was not observed")
	}
	sendHeld(t, session.observer, rig.server.URL, http.StatusOK)()
	if session.observer.authenticationRefused() {
		t.Fatal("a success sent after the refusal did not count as authentication recovering")
	}
	states, err := rig.manager.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].State != "connected" {
		t.Fatalf("status = %+v, want connected", states)
	}
}
