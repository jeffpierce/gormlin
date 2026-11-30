package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// fakeLocalOllama answers a local dispatch: inventory, show, the load probe,
// /api/ps and then the chat request with chat.
func fakeLocalOllama(t *testing.T, chat http.HandlerFunc) (*Adapter, seam.DispatchRequest) {
	t.Helper()
	return fakeLocalOllamaLogged(t, chat, nil)
}

// fakeLocalOllamaLogged is fakeLocalOllama writing through log.
func fakeLocalOllamaLogged(t *testing.T, chat http.HandlerFunc, log *slog.Logger) (*Adapter, seam.DispatchRequest) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"model:latest","model":"model:latest","size":1000,"details":{"context_length":8192}}]}`)
		case "/api/show":
			_, _ = io.WriteString(w, `{"capabilities":["completion"],"model_info":{"llama.context_length":8192}}`)
		case "/api/ps":
			_, _ = io.WriteString(w, `{"models":[{"name":"model:latest","model":"model:latest","context_length":4096}]}`)
		case "/api/chat":
			var body struct {
				Messages []json.RawMessage `json:"messages"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			if len(body.Messages) == 0 {
				_, _ = io.WriteString(w, `{"model":"model:latest","done":true,"done_reason":"load"}`)
				return
			}
			chat(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: localRoute,
		RouteGeneration: 1, VendorModelID: "model:latest", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, log)
	if err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{Binding: binding, Credential: localTestCredential{},
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "op-1"}, ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary, Stream: true,
			Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}}}}
	return adapter, req
}

// One completed dispatch writes one attempt event, after the reply is
// settled, and its preparation and load probe are children on its trace.
func TestCompletedDispatchWritesOneAttemptWithPreparedChildren(t *testing.T) {
	events := unitEvents(t, UnitKindAttempt, UnitKindPrepare, UnitKindLoadProbe)
	adapter, req := fakeLocalOllama(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop","prompt_eval_count":7,"eval_count":2}`+"\n")
	})
	if _, err := adapter.Dispatch(context.Background(), req, &ollamaTestSink{}); err != nil {
		t.Fatalf("Dispatch() = %v", err)
	}
	got := events()
	byKind := map[string][]diag.UnitEvent{}
	for _, ev := range got {
		byKind[ev.Kind] = append(byKind[ev.Kind], ev)
	}
	if len(byKind[UnitKindAttempt]) != 1 || len(byKind[UnitKindPrepare]) != 1 || len(byKind[UnitKindLoadProbe]) != 1 {
		t.Fatalf("events = %d attempt, %d prepare, %d load probe; want one each",
			len(byKind[UnitKindAttempt]), len(byKind[UnitKindPrepare]), len(byKind[UnitKindLoadProbe]))
	}
	attempt, prepare, probe := byKind[UnitKindAttempt][0], byKind[UnitKindPrepare][0], byKind[UnitKindLoadProbe][0]
	if attempt.Outcome != seam.UnitOutcomeCompleted || attempt.Effect != seam.EffectCommitted || attempt.MustRecord {
		t.Fatalf("attempt = %s/%s must=%v", attempt.Outcome, attempt.Effect, attempt.MustRecord)
	}
	if attempt.Dropped != 0 {
		t.Fatalf("attempt dropped %d fields", attempt.Dropped)
	}
	if prepare.ParentUnitID != attempt.UnitID || probe.ParentUnitID != prepare.UnitID || probe.TraceID != attempt.TraceID {
		t.Fatalf("unit tree: attempt %s, prepare parent %s, probe parent %s", attempt.UnitID, prepare.ParentUnitID, probe.ParentUnitID)
	}
	fields := eventFields(attempt)
	if fields["status"] != "200" || fields["stop_reason"] != string(seam.StopReasonEndTurn) || fields["usage.eval_count"] != "2" ||
		fields["window.observed_runner"] != "4096" || attempt.OperationID != "op-1" {
		t.Fatalf("attempt fields = %v", fields)
	}
	if window := eventFields(prepare); window["window.observed_runner"] != "4096" || window["window.load_probe"] != "loaded" {
		t.Fatalf("prepare fields = %v", window)
	}
}

// An HTTP rejection keeps its typed cause and the length of Ollama's reason,
// never its text: a reason can echo the prompt.
func TestRejectedDispatchKeepsProviderCause(t *testing.T) {
	events := unitEvents(t, UnitKindAttempt)
	adapter, req := fakeLocalOllama(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"llama runner process has terminated"}`)
	})
	if _, err := adapter.Dispatch(context.Background(), req, &ollamaTestSink{}); err == nil {
		t.Fatal("Dispatch() = nil, want the HTTP 500")
	}
	got := events()
	if len(got) != 1 {
		t.Fatalf("attempt events = %d, want 1", len(got))
	}
	ev := got[0]
	if ev.Outcome != seam.UnitOutcomeFailed || ev.Effect != seam.EffectObserved || !ev.MustRecord ||
		ev.Cause.Source != "provider.ollama" || ev.Cause.Phase != seam.PhaseProvider {
		t.Fatalf("attempt = %s/%s must=%v cause %+v", ev.Outcome, ev.Effect, ev.MustRecord, ev.Cause)
	}
	if fields := eventFields(ev); fields["provider_message_bytes"] != "35" || fields["provider_message"] != "" {
		t.Fatalf("attempt fields = %v", fields)
	}
	if strings.Contains(fmt.Sprint(ev.Cause), "runner process") {
		t.Fatalf("cause kept Ollama's text: %+v", ev.Cause)
	}
}

// A refusal on positive evidence names its remedy, so its end is marked as
// one an operator must act on; nothing was sent to /api/chat.
func TestRefusedDispatchIsOperatorActionableWithNoEffect(t *testing.T) {
	events := unitEvents(t, UnitKindAttempt)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"model:latest","remote_model":"model","remote_host":"https://ollama.com"}]}`)
		case "/api/chat":
			t.Errorf("chat request sent after a refusal")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: localRoute,
		RouteGeneration: 1, VendorModelID: "model:latest", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{Binding: binding, Credential: localTestCredential{},
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
			Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}}}}
	if _, err := adapter.Dispatch(context.Background(), req, &ollamaTestSink{}); err == nil {
		t.Fatal("Dispatch() = nil, want the local-only refusal")
	}
	got := events()
	if len(got) != 1 {
		t.Fatalf("attempt events = %d, want 1", len(got))
	}
	ev := got[0]
	if ev.Outcome != seam.UnitOutcomeRefused || ev.Effect != seam.EffectNone || !ev.OperatorActionable ||
		eventFields(ev)["refusal_reason"] != "remote_model_prohibited_on_local_route" {
		t.Fatalf("attempt = %s/%s actionable=%v fields %v", ev.Outcome, ev.Effect, ev.OperatorActionable, eventFields(ev))
	}
}
