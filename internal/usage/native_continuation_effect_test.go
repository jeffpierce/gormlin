package usage_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	usage "github.com/jeffpierce/gormlin/internal/usage"
)

type continuationCredential struct{}

func (continuationCredential) ReferenceID() seam.CredentialReferenceID                    { return "credential-ref" }
func (continuationCredential) Generation() int64                                          { return 1 }
func (continuationCredential) AuthClass() seam.AuthClass                                  { return seam.AuthClassSubscriptionOAuth }
func (continuationCredential) Env() []string                                              { return nil }
func (continuationCredential) SourceIdentity() string                                     { return "credential-source" }
func (continuationCredential) ApplyCodexAuth(context.Context, seam.CodexAuthTarget) error { return nil }

func TestEffectiveImportUsesKnownZeroWithoutRewritingAcceptedResume(t *testing.T) {
	ctx := context.Background()
	l, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := usage.NewStore(l, nil)
	account := seam.OpaqueID("account-1")
	home, err := seam.NewCodexAccountHomeAffinity(account)
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.BindingCoordinate{AccountID: account, RouteInstanceID: "route-1", RouteGeneration: 3,
		RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", ModelBindingID: "model-binding", VendorModelID: "codex-model", ExecutionMode: seam.ExecutionModeNativeAgent}
	session := &seam.ProviderSession{ProviderSessionID: "fresh-thread"}
	at := time.Now().UTC()
	accepted := seam.UsageAttribution{AttemptID: "attempt-import", OperationID: "operation-import", ConversationID: "conversation",
		HeadID: "head-7", Generation: 7, SelectedBinding: binding, Metadata: seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "lane", IntendedClass: "subscription"},
		CredentialSource: "credential-source", NativeContextMode: seam.ContinuationResume, SourceReceiptID: "source-receipt", AdmittedAt: at,
		ProviderSession: &seam.ProviderSession{ProviderSessionID: "old-thread"}}
	if err := store.BeginAttempt(ctx, accepted); err != nil {
		t.Fatal(err)
	}
	receipt := seam.Receipt{Envelope: seam.Envelope{OperationID: "prior-operation"}, ReceiptID: accepted.SourceReceiptID, Outcome: seam.OutcomeCompleted,
		ActualBinding: &binding, ProviderSession: &seam.ProviderSession{ProviderSessionID: "old-thread"}, NativeHome: home,
		Continuation: &seam.ContinuationDecision{NativeHome: home, CredentialSource: accepted.CredentialSource}}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `INSERT INTO conversations(conversation_id,standing_agent_id,created_at) VALUES(?,?,?)`, "conversation", "agent", at.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operations(operation_id,command_id,conversation_id,state,accepted_at,config_revision) VALUES(?,?,?,?,?,?)`, string(receipt.OperationID), "prior-command", "conversation", "completed", at.Format(time.RFC3339Nano), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO receipts(receipt_id,operation_id,receipt_json,outcome,created_at) VALUES(?,?,?,?,?)`, string(receipt.ReceiptID), string(receipt.OperationID), string(raw), string(receipt.Outcome), at.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	planned := seam.ContinuationDecision{Mode: seam.ContinuationResume, Reason: "same_pinned_home_completed_session", NativeHome: home,
		SourceHead: accepted.HeadID, SourceGeneration: accepted.Generation, SourceReceipt: accepted.SourceReceiptID,
		CredentialSource: accepted.CredentialSource, Session: accepted.ProviderSession}
	completedAt := int64(100)
	effective, failure := continuationpolicy.Decide(ctx, seam.ContinuationEvidence{
		NativeHome: home, Binding: binding, Credential: continuationCredential{}, Decision: &planned,
		History: seam.Transcript{Conversation: seam.Conversation{HeadID: accepted.HeadID, Generation: accepted.Generation},
			Entries: []seam.TranscriptEntry{{}}, Continuation: &seam.ContinuationSnapshot{}},
		Remote: &seam.RemoteContinuation{ThreadID: "old-thread", TurnID: "remote-different-turn", TurnStatus: "completed",
			TurnCompletedAt: &completedAt, ThreadStatus: "idle", Complete: true},
	})
	if failure != nil {
		t.Fatalf("continuation policy failed: %v", failure)
	}
	if effective.Mode != seam.ContinuationImport || effective.SourceReceipt != "" || effective.Session != nil {
		t.Fatalf("remote mismatch decision=%+v; want receipt-free import", effective)
	}
	if err := store.MarkEffect(ctx, accepted.AttemptID, seam.UsageEffect{ProviderSession: session, NativeContinuation: &effective, ObservedAt: at.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	tx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var view seam.UsageAttemptView
	var viewRaw string
	if err = tx.QueryRow(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id=?`, string(accepted.AttemptID)).Scan(&viewRaw); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(viewRaw), &view); err != nil {
		t.Fatal(err)
	}
	if view.Attribution.NativeContextMode != seam.ContinuationResume || view.NativeContinuation == nil || view.NativeContinuation.Mode != seam.ContinuationImport || view.NativeContinuation.Reason != effective.Reason {
		t.Fatalf("planned/effective continuation not retained independently: planned=%q effective=%+v", view.Attribution.NativeContextMode, view.NativeContinuation)
	}
	var baselineRaw string
	if err = tx.QueryRow(ctx, `SELECT baseline_json FROM usage_attempts WHERE attempt_id=?`, string(accepted.AttemptID)).Scan(&baselineRaw); err != nil {
		t.Fatal(err)
	}
	var baseline seam.UsageCounters
	if err = json.Unmarshal([]byte(baselineRaw), &baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.InputTokens == nil || *baseline.InputTokens != 0 || baseline.TotalTokens == nil || *baseline.TotalTokens != 0 {
		t.Fatalf("effective import baseline=%+v; want known zero", baseline)
	}
}

func TestLegacyResumeStillRequiresPriorCumulativeBaseline(t *testing.T) {
	ctx := context.Background()
	l, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := usage.NewStore(l, nil)
	account := seam.OpaqueID("account-1")
	home, err := seam.NewCodexAccountHomeAffinity(account)
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.BindingCoordinate{AccountID: account, RouteInstanceID: "route-1", RouteGeneration: 3,
		RouteTypeID: "codex-native", ModelBindingID: "model-binding", VendorModelID: "codex-model", ExecutionMode: seam.ExecutionModeNativeAgent}
	at := time.Now().UTC()
	accepted := seam.UsageAttribution{AttemptID: "attempt-resume", OperationID: "operation-resume", ConversationID: "conversation", HeadID: "head-7", Generation: 7,
		SelectedBinding: binding, Metadata: seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "lane", IntendedClass: "subscription"}, CredentialSource: "credential-source",
		NativeContextMode: seam.ContinuationResume, SourceReceiptID: "source-receipt", ProviderSession: &seam.ProviderSession{ProviderSessionID: "thread-1"}, AdmittedAt: at}
	if err := store.BeginAttempt(ctx, accepted); err != nil {
		t.Fatal(err)
	}
	receipt := seam.Receipt{Envelope: seam.Envelope{OperationID: "prior-operation"}, ReceiptID: accepted.SourceReceiptID, Outcome: seam.OutcomeCompleted, ActualBinding: &binding,
		ProviderSession: &seam.ProviderSession{ProviderSessionID: "thread-1"}, NativeHome: home,
		Continuation: &seam.ContinuationDecision{NativeHome: home, CredentialSource: accepted.CredentialSource}}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `INSERT INTO conversations(conversation_id,standing_agent_id,created_at) VALUES(?,?,?)`, "conversation", "agent", at.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operations(operation_id,command_id,conversation_id,state,accepted_at,config_revision) VALUES(?,?,?,?,?,?)`, string(receipt.OperationID), "prior-command", "conversation", "completed", at.Format(time.RFC3339Nano), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO receipts(receipt_id,operation_id,receipt_json,outcome,created_at) VALUES(?,?,?,?,?)`, string(receipt.ReceiptID), string(receipt.OperationID), string(raw), string(receipt.Outcome), at.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkEffect(ctx, accepted.AttemptID, seam.UsageEffect{ProviderSession: accepted.ProviderSession, ObservedAt: at.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	tx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var baseline sql.NullString
	if err = tx.QueryRow(ctx, `SELECT baseline_json FROM usage_attempts WHERE attempt_id=?`, string(accepted.AttemptID)).Scan(&baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.Valid {
		t.Fatalf("legacy resume baseline=%s; want unknown without prior complete cumulative usage", baseline.String)
	}
}
