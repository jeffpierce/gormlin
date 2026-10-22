package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type policyMessageInvocation struct {
	command  seam.SendCommand
	usage    *usage.Store
	sink     *policyMessageObserverSink
	terminal chan seam.OpaqueID
}

func newPolicyMessageInvocation(t *testing.T, f *childRouteObserver, choice seam.RouteModelCoordinate) policyMessageInvocation {
	t.Helper()
	route, err := f.store.EnsureStandingRoute(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	created, err := f.store.NewConversation(f.ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: seam.NewOpaqueID(), Endpoint: f.origin.Endpoint}, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision})
	if err != nil || created.Attachment == nil {
		t.Fatalf("create policy conversation: mutation=%+v error=%v", created, err)
	}
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: f.origin.Endpoint, AttachmentID: created.Attachment.AttachmentID,
		AttachmentRevision: created.Attachment.Revision, ConversationID: created.Conversation.ConversationID}}
	command := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand, ConfigRevision: seam.ConfigRevisionInt(2)},
		Origin: &origin, CommandID: seam.NewOpaqueID(), StandingAgentID: created.Conversation.StandingAgentID,
		ConversationID: created.Conversation.ConversationID, ConversationHeadID: created.Conversation.HeadID,
		ExpectedConversationGeneration: created.Conversation.Generation, MessageID: seam.NewOpaqueID(),
		MessageGeneration: seam.FirstMessageGeneration, ExecutionMode: choice.ExecutionMode,
		RouteModel: &choice.RouteModelIntent, Input: seam.TextContent("observer live park and resume")}
	usageStore := usage.NewStore(f.db, nil)
	usageStore.RequirePolicy()
	usageStore.SetPolicyParkWriter(f.store.CreatePolicyParkTx)
	if err = usageStore.SetPolicyAdmissionAuthority(usage.PolicyAdmissionAuthority{Prepare: f.store.PreparePolicyAdmissionTx,
		Finalize: f.store.FinalizePolicyAdmissionTx, GuardEffect: f.store.GuardPolicyEffectTx,
		ObserveDispatch: f.store.ObservePolicyDispatchTx}); err != nil {
		t.Fatal(err)
	}
	return policyMessageInvocation{command: command, usage: usageStore, sink: newPolicyMessageObserverSink(), terminal: make(chan seam.OpaqueID, 1)}
}

func newPolicyMessageAuthority(t *testing.T, f *childRouteObserver, store *usage.Store, terminal chan seam.OpaqueID) *message.Authority {
	t.Helper()
	authority := message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store,
		UsageStore: store, PolicyParks: true, ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory),
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		}, Classifier: childObserverClassifier{}, OnTerminal: func(id seam.OpaqueID) {
			if terminal != nil {
				terminal <- id
			}
		}})
	return authority
}

func applyObserverZeroTimeLimit(t *testing.T, f *childRouteObserver) {
	t.Helper()
	_, metadata, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(1), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	now := time.Now().UTC()
	scope := seam.RequestLimitScope{AccountID: "observer-account", RouteInstanceID: "observer-route", VendorModelID: "future-model",
		ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "observer-payer", IntendedClass: metadata.IntendedClass}
	rule := seam.TimeLimitRule{PolicyID: "observer-zero-time-message", Scope: scope, Enabled: true,
		LimitMilliseconds: 0, WindowStart: now.Add(-time.Minute), WindowEnd: now.Add(time.Hour)}
	receipt, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-message-time-limit", ExpectedRevision: 1,
		Source: "test", Patch: seam.ConfigPatch{TimeLimit: &rule}})
	if err != nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil || *receipt.ResultingRevision != 2 {
		t.Fatalf("apply zero time rule: receipt=%+v error=%v", receipt, err)
	}
}

func awaitPolicyMessagePark(t *testing.T, f *childRouteObserver, principal, operation seam.OpaqueID) seam.PolicyParkView {
	t.Helper()
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		page, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: principal, OperationID: operation})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 1 {
			return page.Items[0]
		}
		select {
		case <-deadline.C:
			t.Fatalf("actual message authority did not retain a policy park for operation %s", operation)
		case <-ticker.C:
		}
	}
}

func assertMessageParkedWithoutEffect(t *testing.T, f *childRouteObserver, call policyMessageInvocation,
	operation seam.OpaqueID, adapter *policyMessageObserverAdapter, authority *message.Authority, expectedCalls int32) {
	t.Helper()
	if adapter.calls.Load() != expectedCalls || adapter.dispatchMarkers.Load() != expectedCalls || adapter.effectMarkers.Load() != expectedCalls {
		t.Fatalf("denied boundary contacted controlled adapter: calls=%d dispatch=%d effect=%d",
			adapter.calls.Load(), adapter.dispatchMarkers.Load(), adapter.effectMarkers.Load())
	}
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 0 || call.sink.errors.Load() != 0 || len(call.terminal) != 0 || authority.Counts()[seam.OutcomeCompleted] != 0 {
		t.Fatalf("park was terminalized before consent: accepted=%d results=%d errors=%d terminal=%d counts=%v",
			call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load(), len(call.terminal), authority.Counts())
	}
	assertParkedDispatchRetained(t, f, operation)
	park, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: f.origin.Endpoint.PrincipalID, OperationID: operation})
	if err != nil || len(park.Items) != 1 {
		t.Fatalf("read retained pending boundary: page=%+v error=%v", park, err)
	}
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var raw string
	if err = read.QueryRow(f.ctx, "SELECT projection_json FROM usage_attempts WHERE attempt_id=?", string(park.Items[0].AttemptID)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var denied seam.UsageAttemptView
	if err = json.Unmarshal([]byte(raw), &denied); err != nil || denied.Outcome != string(seam.OutcomeHeld) || !denied.NoEffectQualified ||
		denied.EffectAt != nil || denied.DispatchedAt != nil || denied.FinishedAt == nil {
		t.Fatalf("parked denial was not an actual retained no-effect boundary: view=%+v error=%v", denied, err)
	}
}

func assertParkedDispatchRetained(t *testing.T, f *childRouteObserver, operation seam.OpaqueID) {
	t.Helper()
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var active int
	var state string
	var terminal sql.NullString
	if err = read.QueryRow(f.ctx, "SELECT active,state,terminal_at FROM dispatch_intents WHERE operation_id=?", string(operation)).Scan(&active, &state, &terminal); err != nil {
		t.Fatal(err)
	}
	var receipts int
	if err = read.QueryRow(f.ctx, "SELECT COUNT(*) FROM receipts WHERE operation_id=?", string(operation)).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if active != 1 || state != "started" || terminal.Valid || receipts != 0 {
		t.Fatalf("parked dispatch was terminalized: active=%d state=%s terminal=%v receipts=%d", active, state, terminal, receipts)
	}
}

func assertPolicyMessageGrant(t *testing.T, f *childRouteObserver, principal, operation, rulingID seam.OpaqueID) {
	t.Helper()
	receipt, err := f.store.ReadPolicyParkRuling(f.ctx, principal, rulingID)
	if err != nil || receipt.OperationID != operation || receipt.State != "resumed" || receipt.AuthorizedAttemptID == "" {
		t.Fatalf("actual resumed ruling linkage: receipt=%+v error=%v", receipt, err)
	}
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var projection string
	if err = read.QueryRow(f.ctx, "SELECT projection_json FROM usage_attempts WHERE attempt_id=?", string(receipt.AuthorizedAttemptID)).Scan(&projection); err != nil {
		t.Fatal(err)
	}
	var attempt seam.UsageAttemptView
	if err = json.Unmarshal([]byte(projection), &attempt); err != nil {
		t.Fatal(err)
	}
	if attempt.PolicyAuthorization == nil || !attempt.PolicyAuthorization.ConsumesGrant || !attempt.PolicyAuthorization.SendOnce ||
		attempt.PolicyAuthorization.RulingCommandID != rulingID || attempt.DispatchedAt == nil || attempt.FinishedAt == nil ||
		attempt.NoEffectQualified || attempt.EffectAt == nil {
		t.Fatalf("resumed attempt does not reflect actual grant/effect/dispatch: %+v", attempt)
	}
	rows, err := read.Query(f.ctx, "SELECT projection_json FROM usage_attempts WHERE operation_id=?", string(operation))
	if err != nil {
		t.Fatal(err)
	}
	count, dispatched := 0, 0
	for rows.Next() {
		var raw string
		var view seam.UsageAttemptView
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal([]byte(raw), &view)
		}
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		count++
		if view.DispatchedAt != nil {
			dispatched++
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	var terminals int
	if err = read.QueryRow(f.ctx, "SELECT COUNT(*) FROM receipts WHERE operation_id=? AND outcome='completed'", string(operation)).Scan(&terminals); err != nil {
		t.Fatal(err)
	}
	if count != 2 || dispatched != 1 || terminals != 1 {
		t.Fatalf("original operation accounting: attempts=%d dispatched=%d completed_receipts=%d", count, dispatched, terminals)
	}
}

func awaitPolicyMessageResult(t *testing.T, sink *policyMessageObserverSink) seam.Result {
	t.Helper()
	select {
	case result := <-sink.result:
		return result
	case <-time.After(6 * time.Second):
		t.Fatal("resumed message did not produce a terminal result")
		return seam.Result{}
	}
}

func messageContentText(content seam.Content) string {
	var text string
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText {
			text += block.Text
		}
	}
	return text
}

type policyMessageObserverAdapter struct {
	calls           atomic.Int32
	dispatchMarkers atomic.Int32
	effectMarkers   atomic.Int32
	inputs          chan seam.Content
	requests        chan seam.DispatchRequest
}

func (*policyMessageObserverAdapter) BindingID() seam.OpaqueID { return "" }
func (a *policyMessageObserverAdapter) Dispatch(ctx context.Context, request seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := request.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.effectMarkers.Add(1)
	marker, ok := request.UsageObserver.(seam.UsageDispatchObserver)
	if !ok {
		return seam.DispatchOutcome{}, errors.New("usage dispatch marker is unavailable")
	}
	if err := marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.dispatchMarkers.Add(1)
	a.calls.Add(1)
	a.inputs <- request.Command.Input
	a.requests <- request
	content := seam.TextContent("controlled message completed")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: request.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: request.Command.MessageID, Terminal: true})
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content, StopReason: seam.StopReasonEndTurn}, err
}

type policyMessageObserverSink struct {
	accepted       atomic.Int32
	results        atomic.Int32
	errors         atomic.Int32
	acceptedEvents chan seam.Accepted
	result         chan seam.Result
}

func newPolicyMessageObserverSink() *policyMessageObserverSink {
	return &policyMessageObserverSink{acceptedEvents: make(chan seam.Accepted, 1), result: make(chan seam.Result, 1)}
}
func (s *policyMessageObserverSink) Accepted(accepted seam.Accepted) error {
	s.accepted.Add(1)
	s.acceptedEvents <- accepted
	return nil
}
func (s *policyMessageObserverSink) Result(result seam.Result) error {
	s.results.Add(1)
	s.result <- result
	return nil
}
func (s *policyMessageObserverSink) Error(seam.ErrorEvent) error { s.errors.Add(1); return nil }
func (*policyMessageObserverSink) Emit(seam.StreamEvent) error   { return nil }
