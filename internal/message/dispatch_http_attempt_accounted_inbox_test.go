package message

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/provider/openaicompat"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxUsageFixture struct {
	samplingUsage
	dispatched int
	result     seam.UsageAttemptResult
}

func (u *inboxUsageFixture) MarkDispatched(context.Context, seam.OpaqueID, time.Time) error {
	u.dispatched++
	return nil
}

func (u *inboxUsageFixture) FinishAttempt(ctx context.Context, id seam.OpaqueID, result seam.UsageAttemptResult) error {
	u.result = result
	return u.samplingUsage.FinishAttempt(ctx, id, result)
}

type inboxUsageStoreFixture struct{ *attemptInboxFailingStore }

func (s inboxUsageStoreFixture) BindInboxAttempt(context.Context, []seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) error {
	return nil
}

type inboxUsageTransport struct{ requests int }

func (r *inboxUsageTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.requests++
	// The provider sent a well-formed, empty completed reply, so no
	// assistant parts need a working-turn journal in this fixture.
	body := `{"id":"reply","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

type inboxAnthropicCodec struct{}

func (inboxAnthropicCodec) EncodeBody(seam.DispatchRequest) ([]byte, error) { return []byte(`{}`), nil }

func TestAccountedInboxDeliveryWriteFailureStopsBeforeProviderSend(t *testing.T) {
	for _, fixture := range []struct {
		name  string
		write error
		route string
	}{
		{"openai_compatible_success", nil, providerconfig.RouteTypeOpenAICompatHTTP},
		{"openai_compatible_timeout", &attemptInboxWriteTimeout{}, providerconfig.RouteTypeOpenAICompatHTTP},
		{"anthropic_dial_shaped_timeout", &net.OpError{Op: "dial", Net: "tcp", Err: &attemptInboxWriteTimeout{}}, "RT-ANTHROPIC-API-MESSAGES"},
		{"openai_local_timeout", &attemptInboxWriteTimeout{}, openai.RouteType},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var logs bytes.Buffer
			log, ring := pagedLog(&logs)
			wire := &inboxUsageTransport{}
			client := &http.Client{Transport: wire}
			binding := seam.BindingCoordinate{ModelBindingID: "fixture-binding", AccountID: "fixture-account",
				RouteInstanceID: "fixture-route", RouteGeneration: 1, RouteTypeID: seam.OpaqueID(fixture.route),
				VendorModelID: "fixture", ExecutionMode: seam.ExecutionModeOrdinary}
			var adapter seam.ProviderAdapter
			childKind := openaicompat.UnitKindAttempt
			switch fixture.route {
			case "RT-ANTHROPIC-API-MESSAGES":
				adapter = anthropic.NewAdapterAtBase(binding.ModelBindingID, client, "https://provider.test",
					inboxAnthropicCodec{}, nil, log)
				childKind = anthropic.UnitKindAttempt
			case openai.RouteType:
				childKind = ""
				var err error
				adapter, err = openai.NewAdapter(binding, "https://api.openai.com", client, nil, log)
				if err != nil {
					t.Fatal(err)
				}
			default:
				var err error
				adapter, err = openaicompat.NewAdapter(binding, providerconfig.CompatSettings{
					SchemaVersion: providerconfig.SchemaVersion, BaseURL: "https://provider.test",
					DisplayName: "Fixture provider", HostKind: compatdialect.KindCustom, PriceSource: compatdialect.PriceUnpriced,
				}, client, nil, log)
				if err != nil {
					t.Fatal(err)
				}
			}
			store := inboxUsageStoreFixture{&attemptInboxFailingStore{fakeStore: &fakeStore{}, err: fixture.write, failFirst: true}}
			usage := &inboxUsageFixture{}
			a := &Authority{requestPacer: newProviderPacer(0), log: log, store: store,
				counts: make(map[seam.Outcome]int), usageStore: usage}
			op := &opState{operationID: "operation", traceID: "00112233445566778899aabbccddeeff",
				commandID: "command", configRevision: seam.ConfigRevisionInt(9), inboxStartItems: []seam.OpaqueID{"queued"}}
			cmd := seam.SendCommand{CommandID: op.commandID, Envelope: seam.Envelope{OperationID: op.operationID, TraceID: op.traceID},
				ModelBindingID: binding.ModelBindingID, MessageID: "message",
				Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}}}
			req := seam.DispatchRequest{Binding: binding, Command: cmd, Credential: witnessHTTPHandle{}, MaxTokens: 64}
			job := &dispatchJob{op: op, cmd: cmd, binding: binding, provider: providerSnapshot{
				adapter: adapter, hasMetadata: true, metadata: seam.UsageBindingMetadata{VendorID: "fixture-vendor",
					BillingLaneID: "fixture-lane", IntendedClass: "api"},
			}}
			down := newSequencedSink(&fakeSink{}, op.configRevision, op, cmd, "session")
			out, err := a.dispatchWithHTTPRetry(context.Background(), job, adapter, req, down, down)
			terminal := seam.OutcomeCompleted
			if fixture.write != nil {
				terminal = seam.OutcomeFailed
			}
			a.finalize(job, terminal, nil)
			if usage.dispatched != 1 || len(usage.begun) != 1 || usage.finished != 1 ||
				len(store.writes) != 1 || store.writes[0] != seam.InboxStateDelivered {
				t.Fatalf("usage begun=%d dispatched=%d finished=%d, HTTP calls=%d, inbox writes=%v; want one attempt and no contradictory settlement",
					len(usage.begun), usage.dispatched, usage.finished, wire.requests, store.writes)
			}
			owners := byKind(t, &logs, UnitKindProviderAttempt)
			if len(owners) != 1 {
				t.Fatalf("want one owner event: owners=%v", owners)
			}
			owner := owners[0]
			attempts := []map[string]any{owner}
			if childKind != "" {
				children := byKind(t, &logs, childKind)
				if len(children) != 1 {
					t.Fatalf("want one adapter event: children=%v", children)
				}
				attempts = append(attempts, children[0])
			}
			if fixture.write == nil {
				if err != nil || wire.requests != 1 || out.TerminalEventType != seam.StreamMessageCompleted ||
					owner["effect_state"] != "committed" || pages(ring) != 0 {
					t.Fatalf("success: request count=%d terminal=%v err=%v owner=%v pages=%d",
						wire.requests, out.TerminalEventType, err, owner, pages(ring))
				}
				return
			}
			if !errors.Is(err, fixture.write) || wire.requests != 0 || out.Started == nil || *out.Started || out.TerminalEventType != "" {
				t.Fatalf("blocked send: request count=%d started=%v terminal=%v err=%v", wire.requests, out.Started, out.TerminalEventType, err)
			}
			if job.possibleProviderEffect || usage.result.HostEstimate != nil || usage.result.Outcome != string(seam.OutcomeFailed) ||
				usage.result.NoEffectQualified {
				t.Fatalf("record known no-send without undoing the accounting effect marker: may have sent=%v usage=%+v",
					job.possibleProviderEffect, usage.result)
			}
			for _, row := range attempts {
				cause, _ := row["cause"].(map[string]any)
				if row["level"] != "ERROR" || row["effect_state"] != "none" || row["outcome"] != "failed" || cause["type"] != "inbox_write_failed" {
					t.Fatalf("wrong attempt outcome: %v", row)
				}
			}
			var wantCauseEvent any
			if len(attempts) == 2 {
				wantCauseEvent = attempts[1]["event_id"]
			}
			if owner["cause_event_id"] != wantCauseEvent || pages(ring) != 1 {
				t.Fatalf("same callback failure must page once: events=%v pages=%d", attempts, pages(ring))
			}
			if strings.Contains(logs.String(), "private inbox storage detail") ||
				strings.Contains(logs.String(), "inbox terminal retention failed") {
				t.Fatal("logs exposed storage details or reported the failed inbox settlement twice")
			}
		})
	}
}
