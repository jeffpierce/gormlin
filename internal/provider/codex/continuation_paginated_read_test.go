package codex

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type paginatedThreadTransport struct {
	methods []string
	params  []any
}

func (*paginatedThreadTransport) Dial(context.Context, []string) error { return nil }
func (t *paginatedThreadTransport) Do(_ context.Context, method string, params any) (json.RawMessage, error) {
	t.methods = append(t.methods, method)
	t.params = append(t.params, params)
	switch method {
	case "thread/read", methodThreadResume:
		return json.RawMessage(`{"thread":{"id":"old-thread","historyMode":"paginated","status":{"type":"idle"}}}`), nil
	case "thread/turns/list":
		return json.RawMessage(`{"data":[{"id":"recorded-turn","status":"completed","completedAt":123}]}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}
func (*paginatedThreadTransport) Notifications() <-chan InboundMessage { return nil }
func (*paginatedThreadTransport) Close() error                         { return nil }

// Resuming a paginated thread reads its newest turn page and never asks for the
// full history, which Codex deprecates with a warning on every such read.
func TestResumeNeverHydratesPaginatedThreadHistory(t *testing.T) {
	transport := &paginatedThreadTransport{}
	a := New("binding", transport, nil)
	control := &seam.ContinuationControl{Decision: seam.ContinuationDecision{Mode: seam.ContinuationResume,
		Session: &seam.ProviderSession{ProviderSessionID: "old-thread", ProviderTurnID: "recorded-turn"}}}
	control.Authorize = func(_ context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
		if remote.Failure != "" || remote.TurnID != "recorded-turn" {
			t.Fatalf("remote evidence = %#v", remote)
		}
		return control.Decision, nil
	}
	req := seam.DispatchRequest{PermissionTier: testFullTier, Continuation: control, Binding: seam.BindingCoordinate{VendorModelID: "model"}}
	hostMCP := &hostMCPOperation{host: newHostDispatch(context.Background(), req, nil, hostTestLogger()), log: hostTestLogger()}
	defer hostMCP.host.close()
	defer hostMCP.release()
	if _, failure, err := a.prepareSession(context.Background(), req, hostMCP); err != nil || failure != nil {
		t.Fatalf("prepareSession failure=%#v err=%v (methods %v)", failure, err, transport.methods)
	}
	sawResume := false
	for i, method := range transport.methods {
		params, _ := transport.params[i].(map[string]any)
		if method == methodThreadResume {
			sawResume = true
			if params["excludeTurns"] != true {
				t.Fatalf("thread/resume did not exclude turns: %#v", params)
			}
		}
		if method == "thread/read" && params["includeTurns"] != false {
			t.Fatalf("thread/read %d asked for turns: %#v (methods %v)", i, params, transport.methods)
		}
	}
	if !sawResume {
		t.Fatalf("methods = %v, want a thread/resume", transport.methods)
	}
}
