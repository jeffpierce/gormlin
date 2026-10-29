package codex

import (
	"context"
	"encoding/json"
	"testing"
)

type tipTransport struct {
	method string
	params map[string]any
	page   json.RawMessage
}

func (*tipTransport) Dial(context.Context, []string) error { return nil }
func (t *tipTransport) Do(_ context.Context, method string, params any) (json.RawMessage, error) {
	t.method, t.params = method, params.(map[string]any)
	return t.page, nil
}
func (*tipTransport) Notifications() <-chan InboundMessage { return nil }
func (*tipTransport) Close() error                         { return nil }

// The packaged wave3 second send exposed paginated history. An embedded turn
// may look completed while being incomplete; only the explicit newest page
// qualifies the tip, including a different/active newest turn.
func TestPaginatedTipUsesStableNewestPage(t *testing.T) {
	transport := &tipTransport{page: json.RawMessage(`{"data":[{"id":"newer","status":"inProgress"}],"nextCursor":"older-page"}`)}
	a := New("binding", transport, nil)
	r := a.inspectTip(context.Background(), json.RawMessage(`{"thread":{"id":"thread","historyMode":"paginated","status":{"type":"notLoaded"},"turns":[{"id":"old","status":"completed"}]}}`), false)
	if transport.method != "thread/turns/list" || transport.params["threadId"] != "thread" || transport.params["sortDirection"] != "desc" || transport.params["limit"] != 1 || transport.params["itemsView"] != "notLoaded" {
		t.Fatalf("wrong newest-page query: %s %#v", transport.method, transport.params)
	}
	if !r.Complete || r.TurnID != "newer" || r.TurnStatus != "inProgress" || r.HistoryMode != "paginated" {
		t.Fatalf("tip observation used stale embedded history: %#v", r)
	}
	for _, raw := range []string{`{}`, `{"data":null}`, `{"data":[]}`, `{"data":[{"id":"x"}]}`} {
		transport.page = json.RawMessage(raw)
		r = a.inspectTip(context.Background(), json.RawMessage(`{"thread":{"id":"thread","historyMode":"paginated","status":{"type":"idle"}}}`), false)
		if r.Complete || r.Failure == "" {
			t.Fatalf("unqualified page accepted: %s", raw)
		}
	}
}
