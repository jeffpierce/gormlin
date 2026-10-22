package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func TestPolicyParkAtomicObserver(t *testing.T) {
	f := newChildRouteObserver(t)
	route, err := f.store.EnsureStandingRoute(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := f.origin.Endpoint
	f.store.SetCurrentEndpoint(endpoint)
	f.store.EnablePolicyParks()
	metadata := seam.UsageBindingMetadata{}
	now := time.Now().UTC()
	scope := seam.RequestLimitScope{AccountID: "observer-account", RouteInstanceID: "observer-route", VendorModelID: "future-model",
		ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "observer-payer"}
	// Resolve the exact lane class from the current picker-authority result.
	_, baseMetadata, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(1), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	scope.IntendedClass = baseMetadata.IntendedClass
	rule := seam.TimeLimitRule{PolicyID: "observer-zero-time", Scope: scope, Enabled: true, LimitMilliseconds: 0,
		WindowStart: now.Add(-time.Minute), WindowEnd: now.Add(time.Hour)}
	configReceipt, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-time-policy", ExpectedRevision: 1,
		Source: "test", Patch: seam.ConfigPatch{TimeLimit: &rule}})
	if err != nil || configReceipt.Outcome != "applied" || configReceipt.ResultingRevision == nil || *configReceipt.ResultingRevision != 2 {
		t.Fatalf("apply time policy: receipt=%+v error=%v", configReceipt, err)
	}
	choice, metadata, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(2), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	created, err := f.store.NewConversation(f.ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "observer-park-conversation", Endpoint: endpoint}, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision})
	if err != nil || created.Attachment == nil {
		t.Fatalf("create new conversation: mutation=%+v error=%v", created, err)
	}
	origin := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint,
		AttachmentID: created.Attachment.AttachmentID, AttachmentRevision: created.Attachment.Revision, ConversationID: created.Conversation.ConversationID}}
	cmd := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand, OperationID: "observer-park-operation",
		TraceID: "observer-park-trace", ConfigRevision: seam.ConfigRevisionInt(2), CreatedAt: now}, Origin: &origin,
		CommandID: "observer-park-command", StandingAgentID: created.Conversation.StandingAgentID, ConversationID: created.Conversation.ConversationID,
		ConversationHeadID: created.Conversation.HeadID, ExpectedConversationGeneration: created.Conversation.Generation,
		MessageID: "observer-park-message", MessageGeneration: seam.FirstMessageGeneration, ExecutionMode: choice.ExecutionMode,
		RouteModel: &choice.RouteModelIntent, Input: seam.TextContent("observer source-only admission")}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: cmd.OperationID, TraceID: cmd.TraceID,
		ConfigRevision: cmd.ConfigRevision, CreatedAt: now}, Input: &cmd.Input, CommandID: cmd.CommandID, StandingAgentID: cmd.StandingAgentID,
		ConversationID: cmd.ConversationID, ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration,
		MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, SelectedBinding: choice.BindingProjection(),
		SelectedRouteModel: &choice, State: seam.AcceptanceAccepted, ReceiptID: "observer-park-receipt"}
	if err = f.store.BeginDispatch(f.ctx, cmd, accepted); err != nil {
		t.Fatal(err)
	}
	if err = f.store.MarkDispatchStarted(f.ctx, accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	attr := seam.UsageAttribution{AttemptID: "observer-park-attempt", OperationID: accepted.OperationID, TraceID: accepted.TraceID,
		CommandID: cmd.CommandID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, ConversationID: cmd.ConversationID,
		HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration, StandingAgentID: cmd.StandingAgentID, DispatchOrdinal: 1,
		RequestedBinding: choice.BindingProjection(), SelectedBinding: choice.BindingProjection(), SelectedRouteModel: &choice, Metadata: metadata,
		CredentialReferenceID: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration,
		ConfigRevision: seam.ConfigRevisionInt(2), SourceReceiptID: accepted.ReceiptID, AdmittedAt: now}
	state := json.RawMessage(`{"private_continuation":"must not leave checkpoint"}`)
	preparation := seam.PolicyParkPreparation{Checkpoint: seam.PolicyParkCheckpoint{SchemaVersion: seam.PolicyParkCheckpointSchema,
		OperationID: accepted.OperationID, PendingAttemptID: attr.AttemptID, Phase: "dispatch", WorkingRevision: 0,
		BoundaryDigest: strings.Repeat("a", 64), State: state}}
	usageStore := usage.NewStore(f.db, nil)
	usageStore.RequirePolicy()
	injected := errors.New("observer injected failure after park write")
	usageStore.SetPolicyParkWriter(func(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
		if err := f.store.CreatePolicyParkTx(ctx, tx, view, p); err != nil {
			return err
		}
		return injected
	})
	if err = usageStore.BeginPreparedAttempt(f.ctx, attr, preparation); !errors.Is(err, injected) {
		t.Fatalf("injected error after actual park write was not returned: %v", err)
	}
	assertPolicyParkRows(t, f.db, attr.AttemptID, 0, 0, nil)
	usageStore.SetPolicyParkWriter(f.store.CreatePolicyParkTx)
	err = usageStore.BeginPreparedAttempt(f.ctx, attr, preparation)
	requireParkPolicyCode(t, err, seam.CodeTimeLimit)
	var admission *usage.AdmissionError
	if !errors.As(err, &admission) || !admission.AttemptRetained() {
		t.Fatalf("held admission was not retained: %v", err)
	}
	page, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: endpoint.PrincipalID, OperationID: accepted.OperationID})
	if err != nil || len(page.Items) != 1 || page.Total != 1 || page.Items[0].AttemptID != attr.AttemptID || page.Items[0].TimePolicy == nil || page.Items[0].TimePolicy.Outcome != "held" {
		t.Fatalf("body-free park read: page=%+v error=%v", page, err)
	}
	public, _ := json.Marshal(page)
	if strings.Contains(string(public), "private_continuation") || strings.Contains(string(public), "checkpoint") {
		t.Fatalf("public park view exposed private checkpoint data: %s", public)
	}
	replayErr := usageStore.BeginPreparedAttempt(f.ctx, attr, preparation)
	requireParkPolicyCode(t, replayErr, seam.CodeTimeLimit)
	changed := preparation
	changed.Checkpoint.State = json.RawMessage(`{"private_continuation":"changed"}`)
	err = usageStore.BeginPreparedAttempt(f.ctx, attr, changed)
	requireParkPolicyCode(t, err, seam.CodeConversationActionConflict)
	expected, _ := json.Marshal(preparation.Checkpoint)
	assertPolicyParkRows(t, f.db, attr.AttemptID, 1, 1, expected)
	exercisePolicyGrantAtomicObserver(t, f, attr, preparation)
}

func requireParkPolicyCode(t *testing.T, err error, code seam.Code) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != code {
		t.Fatalf("policy park error = %v; want %s", err, code)
	}
}

func assertPolicyParkRows(t *testing.T, db *ledger.Ledger, attempt seam.OpaqueID, wantUsage, wantParks int, checkpoint []byte) {
	t.Helper()
	tx, err := db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var usageCount, parkCount int
	if err = tx.QueryRow(context.Background(), `SELECT COUNT(*) FROM usage_attempts WHERE attempt_id=?`, string(attempt)).Scan(&usageCount); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(context.Background(), `SELECT COUNT(*) FROM conversation_policy_parks WHERE park_id=?`, string(attempt)).Scan(&parkCount); err != nil {
		t.Fatal(err)
	}
	if usageCount != wantUsage || parkCount != wantParks {
		t.Fatalf("retained rows usage=%d parks=%d, want %d/%d", usageCount, parkCount, wantUsage, wantParks)
	}
	if checkpoint != nil {
		var raw string
		if err = tx.QueryRow(context.Background(), `SELECT checkpoint_json FROM conversation_policy_parks WHERE park_id=?`, string(attempt)).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if !json.Valid([]byte(raw)) || string(raw) != string(checkpoint) {
			t.Fatalf("original checkpoint changed: got %s want %s", raw, checkpoint)
		}
	} else if parkCount != 0 {
		var absent string
		if err = tx.QueryRow(context.Background(), `SELECT checkpoint_json FROM conversation_policy_parks WHERE park_id=?`, string(attempt)).Scan(&absent); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("unexpected checkpoint after rollback: %q (%v)", absent, err)
		}
	}
}
