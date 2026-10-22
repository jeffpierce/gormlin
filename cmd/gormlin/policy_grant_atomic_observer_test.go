package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// Exercises the production owners on disposable SQLite. No provider is called;
// this protects grant/admission atomicity and the cancellation dispatch fence,
// not the packaged Board or message-continuation workflow.
func exercisePolicyGrantAtomicObserver(t *testing.T, f *childRouteObserver, denied seam.UsageAttribution, original seam.PolicyParkPreparation) {
	t.Helper()
	continuation, err := f.store.ClaimPolicyPark(f.ctx, denied.OperationID, denied.AttemptID)
	if err != nil || continuation.ParkID != denied.AttemptID || continuation.ClaimID != "" ||
		continuation.Command.OperationID != denied.OperationID || continuation.Accepted.CommandID != denied.CommandID ||
		continuation.Checkpoint.BoundaryDigest != original.Checkpoint.BoundaryDigest || continuation.ClaimEndpoint != f.origin.Endpoint {
		t.Fatalf("same-executor continuation read changed ownership or source: %+v, %v", continuation, err)
	}
	command := seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "observer-send-once", Endpoint: f.origin.Endpoint}, ParkID: denied.AttemptID, Action: seam.PolicyParkSendOnce}
	ruling, err := f.store.BeginPolicyParkRuling(f.ctx, command)
	if err != nil || ruling.State != "ready" {
		t.Fatalf("send once intent: %+v, %v", ruling, err)
	}
	// Exact replay survives a now-invalid endpoint incarnation: this is a read
	// of already recorded consent, not another command or another grant.
	replay := command
	replay.Endpoint.Generation++
	if observed, readErr := f.store.BeginPolicyParkRuling(f.ctx, replay); readErr != nil || observed.CommandID != ruling.CommandID || observed.State != "ready" {
		t.Fatalf("ruling replay: %+v, %v", observed, readErr)
	}
	resumed := denied
	resumed.AttemptID, resumed.AdmittedAt, resumed.DispatchOrdinal = "observer-resumed-attempt", time.Now().UTC(), denied.DispatchOrdinal+1
	p := original
	p.Checkpoint.PendingAttemptID = resumed.AttemptID
	p.Resume = &seam.PolicyParkResume{ParkID: denied.AttemptID, RulingCommandID: ruling.CommandID}
	injected := errors.New("observer failure after actual grant consumption")
	faulted := policyObserverUsageStore(t, f, func(ctx context.Context, tx *ledger.WriteTx, v seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
		if err := f.store.FinalizePolicyAdmissionTx(ctx, tx, v, p); err != nil {
			return err
		}
		return injected
	})
	if err = faulted.BeginPreparedAttempt(f.ctx, resumed, p); !errors.Is(err, injected) {
		t.Fatalf("actual consumed grant rollback: %v", err)
	}
	assertPolicyParkRows(t, f.db, resumed.AttemptID, 0, 0, nil)
	retained, err := f.store.ReadPolicyParkRuling(f.ctx, command.Endpoint.PrincipalID, command.CommandID)
	if err != nil || retained.State != "ready" || retained.AuthorizedAttemptID != "" {
		t.Fatalf("rolled back grant was consumed: %+v, %v", retained, err)
	}
	store := policyObserverUsageStore(t, f, f.store.FinalizePolicyAdmissionTx)
	if err = store.BeginPreparedAttempt(f.ctx, resumed, p); err != nil {
		t.Fatalf("resume admission: %v", err)
	}
	retained, err = f.store.ReadPolicyParkRuling(f.ctx, command.Endpoint.PrincipalID, command.CommandID)
	if err != nil || retained.State != "resuming" || retained.AuthorizedAttemptID != resumed.AttemptID {
		t.Fatalf("grant not linked to actual admission: %+v, %v", retained, err)
	}
	_, claimErr := f.store.ClaimPolicyPark(f.ctx, denied.OperationID, denied.AttemptID)
	requireParkPolicyCode(t, claimErr, seam.CodeUnsafeRetry)
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	err = read.QueryRow(f.ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(resumed.AttemptID)).Scan(&raw)
	read.Close()
	var view seam.UsageAttemptView
	if err != nil || json.Unmarshal([]byte(raw), &view) != nil || view.PolicyAuthorization == nil || !view.PolicyAuthorization.ConsumesGrant ||
		!view.PolicyAuthorization.SendOnce || view.TimePolicyDecision == nil || view.TimePolicyDecision.Reason != "operator_send_once" || view.DispatchedAt != nil {
		t.Fatalf("one-shot admission projection: %+v, %v", view, err)
	}
	if err = store.BeginPreparedAttempt(f.ctx, resumed, p); err == nil {
		t.Fatal("exact admitted attempt was admitted a second time")
	}
	if err = store.MarkEffect(f.ctx, resumed.AttemptID, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("effect reservation: %v", err)
	}
	cancelCommand := seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "observer-park-cancel", Endpoint: command.Endpoint},
		ParkID: denied.AttemptID, Action: seam.PolicyParkCancel}
	cancelled, err := f.store.BeginPolicyParkRuling(f.ctx, cancelCommand)
	if err != nil || cancelled.State != "cancel_requested" {
		t.Fatalf("durable cancel intent: %+v, %v", cancelled, err)
	}
	err = store.MarkDispatched(f.ctx, resumed.AttemptID, time.Now().UTC())
	requireParkPolicyCode(t, err, seam.CodeCancelled)
	// Lifetime transitions cannot turn an exact original-denial replay into a
	// new admission or a changed-checkpoint conflict.
	requireParkPolicyCode(t, store.BeginPreparedAttempt(f.ctx, denied, original), seam.CodeTimeLimit)
	read, err = f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	if err = read.QueryRow(f.ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(resumed.AttemptID)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal([]byte(raw), &view) != nil || view.EffectAt == nil || view.DispatchedAt != nil || view.NoEffectQualified || view.FinishedAt != nil {
		t.Fatalf("cancel rewrote possible effect or allowed dispatch: %+v", view)
	}
}

func policyObserverUsageStore(t *testing.T, f *childRouteObserver,
	finalize func(context.Context, *ledger.WriteTx, seam.UsageAttemptView, seam.PolicyParkPreparation) error) *usage.Store {
	t.Helper()
	store := usage.NewStore(f.db, nil)
	store.RequirePolicy()
	store.SetPolicyParkWriter(f.store.CreatePolicyParkTx)
	if err := store.SetPolicyAdmissionAuthority(usage.PolicyAdmissionAuthority{Prepare: f.store.PreparePolicyAdmissionTx,
		Finalize: finalize, GuardEffect: f.store.GuardPolicyEffectTx, ObserveDispatch: f.store.ObservePolicyDispatchTx}); err != nil {
		t.Fatal(err)
	}
	return store
}
