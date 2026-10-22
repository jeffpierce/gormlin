package message

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"sync/atomic"
	"testing"
	"time"
)

type delayedLegacyWakeAdapter struct {
	entered, release chan struct{}
	calls            atomic.Int32
}

func (*delayedLegacyWakeAdapter) BindingID() seam.OpaqueID { return testBindingID }
func (a *delayedLegacyWakeAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if a.calls.Add(1) == 1 {
		close(a.entered)
		select {
		case <-a.release:
		case <-ctx.Done():
			return seam.DispatchOutcome{}, ctx.Err()
		}
	}
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := req.UsageObserver.(seam.UsageDispatchObserver).DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	return inboxObserverComplete(), inboxObserverText(sink, "legacy operation actually dispatched after adoption")
}

// A historical wake/invocation association is the migration fixture. Its owner
// is a real accepted host operation and its later effect/dispatch are observed
// through the production usage writer, not preseeded terminal markers.
func TestInboxObserverLegacyWakeDelayedHandoffRecheckedAfterOwnerEnds(t *testing.T) {
	f := newInboxObserver(t, tools.NewRegistry(), func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		t.Fatal("unused fixture provider")
		return seam.DispatchOutcome{}, nil
	})
	f.a.Close()
	adapter := &delayedLegacyWakeAdapter{entered: make(chan struct{}), release: make(chan struct{})}
	config := f.config
	config.Adapters = map[seam.OpaqueID]seam.ProviderAdapter{testBindingID: adapter}
	f.a = New(config)
	t.Cleanup(f.a.Close)
	accepted := f.start(t)
	awaitInboxSignal(t, adapter.entered)
	ctx := context.Background()
	producer, _, _, err := f.store.OpenMessageWorkProducer(ctx, ctx, accepted.OperationID)
	if err != nil {
		close(adapter.release)
		t.Fatal(err)
	}
	binding := testBinding()
	wake, err := f.store.AdmitWake(ctx, producer, seam.WakeCreateCommand{CommandID: "legacy-delayed-wake", ProducerRevision: 1, Source: f.conversation, Destination: f.conversation, Binding: seam.WorkBindingIntent{ModelBindingID: binding.ModelBindingID, AccountID: binding.AccountID, RouteInstanceID: binding.RouteInstanceID, RouteTypeID: binding.RouteTypeID, VendorModelID: binding.VendorModelID, ExecutionMode: binding.ExecutionMode, CredentialReferenceID: "controlled-observer-only", CredentialSourceID: "controlled-observer-only", BillingLaneID: "controlled-observer-only"}, ExpectedConfigRevision: 1, Input: *accepted.Input})
	if err != nil {
		close(adapter.release)
		t.Fatal(err)
	}
	seedLegacyWakeAssociation(t, f, wake, accepted)
	if err := f.store.AdoptLegacyInbox(ctx, f.coord.Endpoint); err != nil {
		close(adapter.release)
		t.Fatal(err)
	}
	items, err := f.store.ListInbox(ctx, f.coord)
	if err != nil || len(items) != 1 || items[0].State != "preparing" || items[0].Cause != "legacy_wake_owner_unsettled" {
		close(adapter.release)
		t.Fatalf("acceptance falsely delivered: %+v %v", items, err)
	}
	close(adapter.release)
	waitTerminal(t, f.done)
	f.a.Close()
	items, err = f.store.ListInbox(ctx, f.coord)
	if err != nil || items[0].State != "preparing" {
		t.Fatal("legacy owner unexpectedly knew adopted inbox item")
	}
	if err := f.store.RecoverInbox(ctx, f.coord.ConversationID, nil); err != nil {
		t.Fatal(err)
	}
	items, err = f.store.ListInbox(ctx, f.coord)
	if err != nil || items[0].State != "delivered" || items[0].OperationID != accepted.OperationID {
		t.Fatalf("late actual handoff was not recovered: %+v %v", items, err)
	}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var attempt string
	err = read.QueryRow(ctx, "SELECT delivery_attempt_id FROM conversation_inbox WHERE item_id=?", wake.WorkOriginID).Scan(&attempt)
	read.Close()
	if err != nil || attempt == "" {
		t.Fatalf("late actual attempt not retained: %q %v", attempt, err)
	}
	replacement := New(config)
	t.Cleanup(replacement.Close)
	if err := replacement.ResumePendingInbox(ctx, f.coord.Endpoint); err != nil {
		t.Fatal(err)
	}
	replacement.activeWG.Wait()
	if adapter.calls.Load() != 1 {
		t.Fatalf("late dispatch replayed: %d", adapter.calls.Load())
	}
	t.Logf("legacy_wake=%s actual_operation=%s actual_attempt=%s before_effect_adoption=preparing after_actual_dispatch_recovery=delivered provider_dispatches=1 replay=false", wake.WorkOriginID, accepted.OperationID, attempt)
}

func seedLegacyWakeAssociation(t *testing.T, f *inboxObserverFixture, wake seam.WakeAdmission, accepted seam.Accepted) {
	t.Helper()
	ctx := context.Background()
	command := seam.WorkDispatchCommand{CommandID: accepted.CommandID, WorkOriginID: wake.WorkOriginID, ProducerRevision: 1, Target: f.conversation, ExpectedConfigRevision: 1, Stream: true}
	request, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(struct {
		Action  string                   `json:"action"`
		Command seam.WorkDispatchCommand `json:"command"`
	}{"work-dispatch", command})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(canonical)
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, "DELETE FROM conversation_inbox WHERE item_id=?", wake.WorkOriginID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO pending_wakes(work_origin_id,standing_agent_id,conversation_id,wake_sequence,state,provider_operation_id) VALUES(?,?,?,?,'admitted',?)", wake.WorkOriginID, wake.Destination.StandingAgentID, wake.Destination.ConversationID, wake.WakeSequence, accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO work_invocations(invocation_id,work_origin_id,command_id,request_digest,request_json,operation_id,created_at) VALUES(?,?,?,?,?,?,?)", seam.NewOpaqueID(), wake.WorkOriginID, accepted.CommandID, hex.EncodeToString(digest[:]), string(request), accepted.OperationID, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
