package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// sessionRig dispatches through a real adapter and keeps what it sent.
type sessionRig struct {
	t       *testing.T
	adapter *Adapter
	binding seam.BindingCoordinate
	sent    []http.Header
	logs    bytes.Buffer
}

func newSessionRig(t *testing.T, route seam.OpaqueID) *sessionRig {
	t.Helper()
	r := &sessionRig{t: t, binding: seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: route, VendorModelID: "gpt-6.3-astra", ExecutionMode: seam.ExecutionModeOrdinary}}
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		r.sent = append(r.sent, req.Header.Clone())
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
			`data: {"type":"response.completed","response":{"status":"completed","output":[{"id":"msg","type":"message","content":[{"type":"output_text","text":"ok"}]}]}}` + "\n\n"))}, nil
	})}
	create := NewAdapter
	if route == SubscriptionRouteType {
		create = NewSubscriptionAdapter
	}
	adapter, err := create(r.binding, "https://api.openai.com", client, nil, slog.New(slog.NewJSONHandler(&r.logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r.adapter = adapter
	return r
}

func (r *sessionRig) dispatch(conversation seam.OpaqueID, purpose, text string) error {
	req := seam.DispatchRequest{Binding: r.binding, Purpose: purpose, Credential: testCredential{},
		Command: seam.SendCommand{ModelBindingID: "binding", ConversationID: conversation, Stream: true, Input: seam.TextContent(text)}}
	if r.binding.RouteTypeID == SubscriptionRouteType {
		req.Credential = subscriptionFixtureCredential{}
	}
	_, err := r.adapter.Dispatch(context.Background(), req, &recordingSink{})
	return err
}

func (r *sessionRig) mustDispatch(conversation seam.OpaqueID, purpose, text string) http.Header {
	r.t.Helper()
	if err := r.dispatch(conversation, purpose, text); err != nil {
		r.t.Fatal(err)
	}
	return r.sent[len(r.sent)-1]
}

func TestSubscriptionSessionHeaders(t *testing.T) {
	r := newSessionRig(t, SubscriptionRouteType)
	first := r.mustDispatch("conversation-private-name", "", "first")
	id := first.Get("session-id")
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		t.Errorf("session-id %q is not a short opaque value", id)
	}
	for name, got := range map[string]http.Header{"first turn": first,
		"next turn": r.mustDispatch("conversation-private-name", "", "second"),
		"summary":   r.mustDispatch("conversation-private-name", seam.PurposeContextCompaction, "summarize")} {
		if got.Get("session-id") != id || got.Get("thread-id") != id {
			t.Errorf("%s: session-id %q, thread-id %q, want both %q", name, got.Get("session-id"), got.Get("thread-id"), id)
		}
	}
	if other := r.mustDispatch("another", "", "first"); other.Get("session-id") == id || other.Get("thread-id") == id {
		t.Errorf("two conversations share the id %q", id)
	}
	if n := strings.Count(r.logs.String(), `"session_headers_sent":true`); n != 4 {
		t.Errorf("log lines that say the headers were sent = %d, want 4\n%s", n, r.logs.String())
	}
}

func TestAPIKeyRouteSendsNoSessionHeaders(t *testing.T) {
	r := newSessionRig(t, RouteType)
	got := r.mustDispatch("conversation", "", "first")
	if len(got.Values("session-id")) != 0 || len(got.Values("thread-id")) != 0 {
		t.Errorf("API-key request carries session headers: %q %q", got.Values("session-id"), got.Values("thread-id"))
	}
	if !strings.Contains(r.logs.String(), `"session_headers_sent":false`) {
		t.Errorf("the log does not say the headers were left out\n%s", r.logs.String())
	}
}

func TestSubscriptionRefusesARequestWithNoConversation(t *testing.T) {
	r := newSessionRig(t, SubscriptionRouteType)
	var refusal *provider.RequestRefusal
	if err := r.dispatch("", "", "first"); !errors.As(err, &refusal) || refusal.Reason != "conversation_id_missing" {
		t.Errorf("error = %v, want the conversation_id_missing refusal", err)
	}
	if len(r.sent) != 0 || !strings.Contains(r.logs.String(), `"reason":"conversation_id_missing"`) {
		t.Errorf("sent %d requests, want 0 and a logged reason\n%s", len(r.sent), r.logs.String())
	}
}
