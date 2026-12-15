package message

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/provider/openaicompat"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type inboxUsageFixture struct {
	*usage.Store
	dispatched int
	result     seam.UsageAttemptResult
}

func (u *inboxUsageFixture) MarkDispatched(ctx context.Context, id seam.OpaqueID, at time.Time) error {
	u.dispatched++
	return u.Store.MarkDispatched(ctx, id, at)
}

func (u *inboxUsageFixture) FinishAttempt(ctx context.Context, id seam.OpaqueID, result seam.UsageAttemptResult) error {
	u.result = result
	return u.Store.FinishAttempt(ctx, id, result)
}

type inboxUsageStoreFixture struct {
	*attemptInboxFailingStore
	bindErr error
}

func (s inboxUsageStoreFixture) BindInboxAttempt(context.Context, []seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) error {
	return s.bindErr
}

type inboxUsageTransport struct {
	requests     int
	status       int
	beforeReturn func()
}

func (r *inboxUsageTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.requests++
	if r.beforeReturn != nil {
		r.beforeReturn()
	}
	// The provider sent a well-formed, empty completed reply, so no
	// assistant parts need a working-turn journal in this fixture.
	body := `{"id":"reply","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`

	if r.status != 200 {
		body = `{"error":{"type":"invalid_request_error","message":"fixture rejected"}}`
	}
	return &http.Response{StatusCode: r.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
}

type inboxAnthropicCodec struct{}

func (inboxAnthropicCodec) EncodeBody(seam.DispatchRequest) ([]byte, error) { return []byte(`{}`), nil }

// This fixture exercises Anthropic's real HTTP/usage lifecycle without
// requiring a working-turn journal for native assistant parts.
func (inboxAnthropicCodec) Decode(_ context.Context, _ io.Reader, _ seam.OpaqueID, sink seam.StreamSink) (anthropic.StreamResult, error) {
	out := anthropic.StreamResult{TerminalEventType: seam.StreamMessageCompleted, StopReason: "end_turn"}
	return out, sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, Terminal: true})
}

func TestAccountedInboxWriteFailureDoesNotBlockOrRetrySend(t *testing.T) {
	for _, fixture := range []struct {
		name                     string
		route                    string
		write, bind, rejectStart bool
		status                   int
	}{
		{"healthy", providerconfig.RouteTypeOpenAICompatHTTP, false, false, false, 200},
		{"compatible_timeout", providerconfig.RouteTypeOpenAICompatHTTP, true, false, false, 200},
		{"anthropic_timeout", "RT-ANTHROPIC-API-MESSAGES", true, false, false, 200},
		{"openai_timeout", openai.RouteType, true, false, false, 200},
		{"openai_bind_timeout", openai.RouteType, false, true, false, 200},
		{"openai_presend_veto", openai.RouteType, true, false, true, 200},
		{"openai_rejection", openai.RouteType, true, false, false, 400},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var logs bytes.Buffer
			log, ring := pagedLog(&logs)
			wire := &inboxUsageTransport{status: fixture.status}
			client := &http.Client{Transport: wire}
			binding := seam.BindingCoordinate{ModelBindingID: "fixture-binding", AccountID: "fixture-account",
				RouteInstanceID: "fixture-route", RouteGeneration: 1, RouteTypeID: seam.OpaqueID(fixture.route),
				VendorModelID: "fixture", ExecutionMode: seam.ExecutionModeOrdinary}
			var adapter seam.ProviderAdapter
			switch fixture.route {
			case "RT-ANTHROPIC-API-MESSAGES":
				adapter = anthropic.NewAdapterAtBase(binding.ModelBindingID, client, "https://provider.test",
					inboxAnthropicCodec{}, inboxAnthropicCodec{}, log)
			case openai.RouteType:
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
			writeErr := &attemptInboxWriteTimeout{}
			store := inboxUsageStoreFixture{attemptInboxFailingStore: &attemptInboxFailingStore{fakeStore: &fakeStore{}}}
			if fixture.write {
				store.err = writeErr
			}
			if fixture.bind {
				store.bindErr = writeErr
			}
			wire.beforeReturn = func() {
				if len(store.writes) != 0 {
					t.Fatal("recorded inbox delivery before provider response")
				}
			}
			home, err := homes.Open(t.TempDir(), log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := home.Close(); err != nil {
					t.Error(err)
				}
			})
			usage := &inboxUsageFixture{Store: usage.NewStore(home, log)}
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
			ctx := context.Background()
			var out seam.DispatchOutcome
			var veto = errors.New("started event rejected")
			wantCalls := 1
			wantInbox := seam.InboxStateDelivered
			if fixture.status != 200 {
				wantInbox = seam.InboxStateFailed // a rejected request hands nothing over
			}
			if fixture.rejectStart {
				wantCalls, wantInbox = 0, seam.InboxStateFailed
				out, err = a.dispatchWithUsage(ctx, job, adapter, req, inboxRejectStartSink{veto})
				if !errors.Is(err, veto) || !usage.result.NoEffectQualified {
					t.Fatalf("pre-send refusal: %v, usage=%+v", err, usage.result)
				}
			} else {
				out, err = a.dispatchWithHTTPRetry(ctx, job, adapter, req, down, down)
			}
			terminal := seam.OutcomeCompleted
			if fixture.status != 200 {
				terminal = seam.OutcomeFailed
			}
			a.finalize(job, terminal, nil)
			if usage.dispatched != wantCalls || wire.requests != wantCalls ||
				len(store.writes) != 1 || store.writes[0] != wantInbox {
				t.Fatalf("usage markers=%d, HTTP calls=%d, inbox writes=%v; want %d and %s",
					usage.dispatched, wire.requests, store.writes, wantCalls, wantInbox)
			}
			summary, summaryErr := usage.Summary(ctx, seam.UsageSummaryRequest{})
			if summaryErr != nil || summary.Totals.Attempts != 1 || summary.Totals.Calls == nil || *summary.Totals.Calls != wantCalls {
				t.Fatalf("usage totals=%+v err=%v, want one attempt and %d calls", summary.Totals, summaryErr, wantCalls)
			}
			now := time.Now().UTC()
			policy, policyErr := usage.PolicySummary(ctx, seam.RequestPolicyQuery{
				Scope: seam.RequestLimitScope{AccountID: string(binding.AccountID), RouteInstanceID: string(binding.RouteInstanceID),
					VendorModelID: binding.VendorModelID, ExecutionMode: binding.ExecutionMode,
					BillingLaneID: "fixture-lane", IntendedClass: "api"},
				WindowStart: now.Add(-time.Hour), WindowEnd: now.Add(time.Hour)})
			if policyErr != nil || policy.Occupied != int64(wantCalls) {
				t.Fatalf("usage policy=%+v err=%v, want %d occupied slots", policy, policyErr, wantCalls)
			}
			if fixture.rejectStart {
				assertInboxWriteDiagnostic(t, &logs, ring, 1)
				return
			}
			if fixture.status == 200 {
				if err != nil || out.TerminalEventType != seam.StreamMessageCompleted || usage.result.Outcome != string(seam.OutcomeCompleted) {
					t.Fatalf("successful provider turn changed: terminal=%v err=%v usage=%+v", out.TerminalEventType, err, usage.result)
				}
			} else {
				var rejection *openai.HTTPError
				if !errors.As(err, &rejection) || rejection.Code != fixture.status || errors.Is(err, writeErr) {
					t.Fatalf("provider error lost precedence: %v", err)
				}
			}
			if fixture.write || fixture.bind {
				wantPages := 1
				if fixture.status != 200 {
					wantPages++ // distinct provider and local failures
				}
				assertInboxWriteDiagnostic(t, &logs, ring, wantPages)
			} else if pages(ring) != 0 {
				t.Fatalf("healthy dispatch raised %d alerts", pages(ring))
			}
		})
	}
}

type inboxRejectStartSink struct{ err error }

func (s inboxRejectStartSink) Emit(seam.StreamEvent) error { return s.err }
