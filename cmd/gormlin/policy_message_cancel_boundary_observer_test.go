package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/policypark"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The callback is paused after the real message authority admits the granted
// attempt but before the provider's usage observer can reserve an effect.
type cancelBoundaryAdapter struct {
	entered        chan seam.DispatchRequest
	release        chan struct{}
	physicalCalls  atomic.Int32
	dispatchMarks  atomic.Int32
	effectAttempts atomic.Int32
}

func (*cancelBoundaryAdapter) BindingID() seam.OpaqueID { return "" }

func (a *cancelBoundaryAdapter) Dispatch(ctx context.Context, request seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	a.entered <- request
	select {
	case <-ctx.Done():
		return seam.DispatchOutcome{}, ctx.Err()
	case <-a.release:
	}
	a.effectAttempts.Add(1)
	if err := request.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.physicalCalls.Add(1)
	marker, ok := request.UsageObserver.(seam.UsageDispatchObserver)
	if !ok {
		return seam.DispatchOutcome{}, errors.New("usage dispatch marker is unavailable")
	}
	if err := marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.dispatchMarks.Add(1)
	content := seam.TextContent("controlled response")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: request.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: request.Command.MessageID, Terminal: true})
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content, StopReason: seam.StopReasonEndTurn}, err
}

func TestPolicyMessageCancelBeforeEffectObserver(t *testing.T) {
	f := newChildRouteObserver(t)
	endpoint := f.origin.Endpoint
	f.store.SetCurrentEndpoint(endpoint)
	f.store.EnablePolicyParks()
	applyObserverCountAndZeroTimeLimits(t, f)
	adapter := &cancelBoundaryAdapter{entered: make(chan seam.DispatchRequest, 1), release: make(chan struct{})}
	f.adapter = adapter
	f.activate()
	choice, _, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(3), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	controller, err := policypark.NewController(f.store, f.config, endpoint.PrincipalID, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	call := newPolicyMessageInvocation(t, f, choice)
	call.command.Envelope.ConfigRevision = seam.ConfigRevisionInt(3)
	authority := newPolicyMessageAuthority(t, f, call.usage, call.terminal)
	accepted, err := authority.Send(f.ctx, call.command, call.sink)
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("message admission: accepted=%+v error=%v", accepted, err)
	}
	park := awaitPolicyMessagePark(t, f, endpoint.PrincipalID, accepted.OperationID)
	if park.State != "parked" {
		t.Fatalf("initial park state=%q, want parked", park.State)
	}
	original := readObserverUsageView(t, f.db, park.AttemptID)
	if original.Outcome != "held" || !original.NoEffectQualified || original.EffectAt != nil || original.DispatchedAt != nil {
		t.Fatalf("original denied boundary changed before grant: outcome=%s no_effect=%t effect=%v dispatched=%v",
			original.Outcome, original.NoEffectQualified, original.EffectAt, original.DispatchedAt)
	}
	assertParkedDispatchRetained(t, f, accepted.OperationID)
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 0 || call.sink.errors.Load() != 0 {
		t.Fatalf("initial hold terminalized unexpectedly: accepted=%d results=%d errors=%d", call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load())
	}

	sendOnce, err := controller.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "observer-boundary-send-once", Endpoint: endpoint}, ParkID: park.ParkID, Action: seam.PolicyParkSendOnce, ObservedConfigRevision: 3})
	if err != nil || sendOnce.State != "ready" {
		t.Fatalf("durable send-once: receipt=%+v error=%v", sendOnce, err)
	}
	select {
	case <-adapter.entered:
	case <-time.After(6 * time.Second):
		t.Fatal("resumed adapter did not reach the pre-effect pause")
	}
	resuming := awaitPolicyRulingState(t, f, endpoint.PrincipalID, sendOnce.CommandID, "resuming")
	if resuming.AuthorizedAttemptID == "" {
		t.Fatal("resuming ruling lacks its actual authorized usage attempt")
	}
	before := readObserverUsageView(t, f.db, resuming.AuthorizedAttemptID)
	if before.EffectAt != nil || before.DispatchedAt != nil || before.FinishedAt != nil || before.NoEffectQualified {
		t.Fatalf("pre-effect attempt already has effect or terminal evidence: effect=%v dispatched=%v finished=%v no_effect=%t",
			before.EffectAt, before.DispatchedAt, before.FinishedAt, before.NoEffectQualified)
	}
	if got := readObserverReservation(t, f.db, resuming.AuthorizedAttemptID); got != 1 {
		t.Fatalf("count reservation before guarded effect=%d, want 1", got)
	}

	// This controller owns only the durable command. It deliberately does not
	// invoke Authority.Cancel, so MarkEffect itself must reject the late effect.
	cancelled, err := controller.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "observer-boundary-cancel", Endpoint: endpoint}, ParkID: park.ParkID, Action: seam.PolicyParkCancel, ObservedConfigRevision: 3})
	if err != nil || cancelled.State != "cancel_requested" {
		t.Fatalf("durable cancel request: receipt=%+v error=%v", cancelled, err)
	}
	close(adapter.release)
	select {
	case <-call.terminal:
	case <-time.After(8 * time.Second):
		_, _ = authority.Cancel(context.Background(), accepted.OperationID)
		t.Fatal("normal message terminalization did not complete after the usage guard refusal")
	}
	select {
	case result := <-call.sink.result:
		if result.Outcome != seam.OutcomeCancelled {
			t.Fatalf("terminal outcome=%q, want cancelled", result.Outcome)
		}
		if result.Error == nil || result.Error.Code != seam.CodeCancelled {
			t.Fatalf("cancelled result lacks the correlated cancellation cause: %+v", result.Error)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled terminal result was not delivered")
	}
	// operation-envelope requires one typed cancellation/error event alongside
	// the single terminal result. It is a correlated wire record, not another
	// accepted human message or a separate explanatory transcript row.
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 1 || call.sink.errors.Load() != 1 {
		t.Fatalf("original message receipts changed: accepted=%d results=%d errors=%d", call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load())
	}
	if adapter.physicalCalls.Load() != 0 || adapter.dispatchMarks.Load() != 0 || adapter.effectAttempts.Load() != 1 {
		t.Fatalf("late effect crossed usage gate: physical=%d dispatch=%d before_effect_calls=%d",
			adapter.physicalCalls.Load(), adapter.dispatchMarks.Load(), adapter.effectAttempts.Load())
	}
	after := readObserverUsageView(t, f.db, resuming.AuthorizedAttemptID)
	if after.NoEffectQualified != true || after.EffectAt != nil || after.DispatchedAt != nil || after.FinishedAt == nil {
		t.Fatalf("guard refusal not retained as terminal no-effect evidence: outcome=%s no_effect=%t effect=%v dispatched=%v finished=%v",
			after.Outcome, after.NoEffectQualified, after.EffectAt, after.DispatchedAt, after.FinishedAt)
	}
	if got := readObserverReservation(t, f.db, resuming.AuthorizedAttemptID); got != 0 {
		t.Fatalf("no-effect cancel retained request reservation=%d, want released", got)
	}
	var released sql.NullInt64
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = read.QueryRow(f.ctx, `SELECT released_at FROM usage_policy_decisions WHERE attempt_id=?`, string(resuming.AuthorizedAttemptID)).Scan(&released)
	read.Close()
	if err != nil || !released.Valid {
		t.Fatalf("count reservation release receipt missing: released_at=%v error=%v", released, err)
	}
	originalAfter := readObserverUsageView(t, f.db, park.AttemptID)
	if originalAfter.Outcome != original.Outcome || originalAfter.NoEffectQualified != original.NoEffectQualified || originalAfter.EffectAt != nil || originalAfter.DispatchedAt != nil {
		t.Fatalf("original denial was rewritten by resumed cancellation: outcome=%s no_effect=%t effect=%v dispatched=%v",
			originalAfter.Outcome, originalAfter.NoEffectQualified, originalAfter.EffectAt, originalAfter.DispatchedAt)
	}
	page, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: endpoint.PrincipalID, OperationID: accepted.OperationID})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("cancelled park remains in the active ruling inbox: parks=%+v error=%v", page.Items, err)
	}
	assertPolicyParkCancelled(t, f, accepted.OperationID, park.ParkID)
	authority.Close()
}

func applyObserverCountAndZeroTimeLimits(t *testing.T, f *childRouteObserver) {
	t.Helper()
	_, metadata, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(1), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	now := time.Now().UTC()
	scope := seam.RequestLimitScope{AccountID: "observer-account", RouteInstanceID: "observer-route", VendorModelID: "future-model",
		ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "observer-payer", IntendedClass: metadata.IntendedClass}
	count := seam.RequestLimitRule{PolicyID: "observer-boundary-count", Scope: scope, Enabled: true, RequestLimit: 1,
		WindowStart: now.Add(-time.Minute), WindowEnd: now.Add(time.Hour)}
	elapsed := seam.TimeLimitRule{PolicyID: "observer-boundary-time", Scope: scope, Enabled: true, LimitMilliseconds: 0,
		WindowStart: count.WindowStart, WindowEnd: count.WindowEnd}
	countReceipt, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-boundary-count", ExpectedRevision: 1,
		Source: "test", Patch: seam.ConfigPatch{RequestLimit: &count}})
	if err != nil || countReceipt.Outcome != "applied" || countReceipt.ResultingRevision == nil || *countReceipt.ResultingRevision != 2 {
		t.Fatalf("apply count rule: receipt=%+v error=%v", countReceipt, err)
	}
	timeReceipt, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-boundary-time", ExpectedRevision: 2,
		Source: "test", Patch: seam.ConfigPatch{TimeLimit: &elapsed}})
	if err != nil || timeReceipt.Outcome != "applied" || timeReceipt.ResultingRevision == nil || *timeReceipt.ResultingRevision != 3 {
		t.Fatalf("apply elapsed-time rule: receipt=%+v error=%v", timeReceipt, err)
	}
}

func awaitPolicyRulingState(t *testing.T, f *childRouteObserver, principal, command seam.OpaqueID, state string) seam.PolicyParkRulingReceipt {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		r, err := f.store.ReadPolicyParkRuling(f.ctx, principal, command)
		if err != nil {
			t.Fatal(err)
		}
		if r.State == state {
			return r
		}
		select {
		case <-deadline.C:
			t.Fatalf("ruling %s state=%q, wanted %q", command, r.State, state)
		case <-ticker.C:
		}
	}
}

func readObserverUsageView(t *testing.T, db *ledger.Ledger, attempt seam.OpaqueID) seam.UsageAttemptView {
	t.Helper()
	read, err := db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var raw string
	if err = read.QueryRow(context.Background(), `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(attempt)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var view seam.UsageAttemptView
	if err = json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func readObserverReservation(t *testing.T, db *ledger.Ledger, attempt seam.OpaqueID) int {
	t.Helper()
	read, err := db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var reserved int
	if err = read.QueryRow(context.Background(), `SELECT reserved FROM usage_policy_decisions WHERE attempt_id=?`, string(attempt)).Scan(&reserved); err != nil {
		t.Fatal(err)
	}
	return reserved
}
