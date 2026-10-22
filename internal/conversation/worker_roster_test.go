package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	_ "modernc.org/sqlite"
)

func TestWorkerRosterProjectsKnownTerminalOutcomes(t *testing.T) {
	finished := time.Date(2026, 10, 17, 14, 42, 39, 0, time.UTC)
	for _, test := range []struct {
		outcome seam.Outcome
		state   seam.WorkerRosterState
	}{
		{seam.OutcomeHeld, seam.WorkerRosterHeld},
		{seam.OutcomeUncertain, seam.WorkerRosterUncertain},
		{seam.OutcomeFailed, seam.WorkerRosterFailed},
	} {
		row := seam.WorkerRosterRow{}
		err := &seam.TypedError{Code: "ERR-POLICY-UNAVAILABLE", Message: "No provider request was sent."}
		projectRosterTerminal(&row, &seam.Result{Outcome: test.outcome, Error: err}, &finished)
		if row.State != test.state || row.Reason != "retained_terminal_receipt" || row.FinishedAt == nil || row.Error != err {
			t.Fatalf("terminal projection lost evidence: %#v", row)
		}
	}
}

func TestWorkerRosterMissingParentRetainsStopProjection(t *testing.T) {
	stopAt := time.Date(2026, 10, 18, 18, 12, 4, 0, time.UTC)
	row := seam.WorkerRosterRow{}
	projectRosterTerminal(&row, &seam.Result{Outcome: seam.OutcomeCompleted}, &stopAt)
	operatorStop := &seam.WorkOperatorStopReceipt{CreatedAt: stopAt}
	projectRosterOperatorStop(&row, &seam.Result{Outcome: seam.OutcomeCompleted}, operatorStop, "rollover-command", true)
	if row.State != seam.WorkerRosterCancelled || row.Reason != "operator_stopped_rollover_gap" || row.FinishedAt == nil || !row.FinishedAt.Equal(stopAt) {
		t.Fatalf("qualified operator stop/rollover projection was lost: %#v", row)
	}
	preAdmission := seam.WorkerRosterRow{State: seam.WorkerRosterAdmitted}
	projectRosterPreAdmissionStop(&preAdmission, &seam.ChildStopReceipt{CreatedAt: stopAt})
	if preAdmission.State != seam.WorkerRosterCancelled || preAdmission.Reason != "retained_pre_admission_stop" || preAdmission.FinishedAt == nil || !preAdmission.FinishedAt.Equal(stopAt) {
		t.Fatalf("qualified pre-admission stop projection was lost: %#v", preAdmission)
	}
	nonterminal := seam.WorkerRosterRow{State: seam.WorkerRosterUnknown}
	projectRosterOperatorStop(&nonterminal, nil, operatorStop, "", true)
	if nonterminal.State != seam.WorkerRosterUnknown || nonterminal.Reason != "operator_stop_requested" {
		t.Fatalf("missing-parent observation invented cancellation status: %#v", nonterminal)
	}
}

func TestWorkerRosterMissingParentResourceRequiresExactScopedAbsence(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "roster.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE work_origins(work_origin_id TEXT,producer_key TEXT,producer_kind TEXT,resource_id TEXT,
	 principal_id TEXT,standing_agent_id TEXT,producer_conversation_id TEXT,origin_kind TEXT);
	 CREATE TABLE dispatch_intents(operation_id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	identity := seam.WorkProducerIdentity{Kind: "message.dispatch", ResourceID: "parent-operation", PrincipalID: "principal",
		StandingAgentID: "standing", ConversationID: "parent-conversation"}
	key, err := producerKey(identity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO work_origins VALUES(?,?,?,?,?,?,?,?)`, "origin", key, identity.Kind, identity.ResourceID,
		identity.PrincipalID, identity.StandingAgentID, identity.ConversationID, "child"); err != nil {
		t.Fatal(err)
	}
	reader := workerRosterSQLReader{db}
	admission := seam.ChildAdmission{WorkOriginID: "origin", Producer: identity}
	missing, err := workerRosterProducerResourceMissingTx(ctx, reader, identity.PrincipalID, admission)
	if err != nil || !missing {
		t.Fatalf("exact scoped parent absence was not recognized: missing=%t err=%v", missing, err)
	}
	if _, err = db.Exec(`INSERT INTO dispatch_intents(operation_id) VALUES(?)`, identity.ResourceID); err != nil {
		t.Fatal(err)
	}
	missing, err = workerRosterProducerResourceMissingTx(ctx, reader, identity.PrincipalID, admission)
	if err != nil || missing {
		t.Fatalf("present parent resource was misclassified as absent: missing=%t err=%v", missing, err)
	}
	if _, err = workerRosterProducerResourceMissingTx(ctx, reader, "another-principal", admission); err == nil {
		t.Fatal("origin outside the requested principal scope was accepted")
	}
}

type workerRosterSQLReader struct{ db *sql.DB }

func (r workerRosterSQLReader) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return r.db.QueryRowContext(ctx, query, args...)
}

// Set GORMLIN_WORKER_ROSTER_FIXTURE_LEDGER to exercise the exact retained
// Source66 result through the same projection used by ReadWorkerRoster.
func TestWorkerRosterOld66RetainedHeldProjection(t *testing.T) {
	path := os.Getenv("GORMLIN_WORKER_ROSTER_FIXTURE_LEDGER")
	if path == "" {
		t.Skip("read-only operator fixture path not configured")
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(context.Background(), "PRAGMA query_only=on"); err != nil {
		t.Fatal(err)
	}
	var payload string
	err = db.QueryRowContext(context.Background(), `SELECT payload_json FROM conversation_frames WHERE operation_id=? AND event_key='result'`, "4d0d6fb980d90aa9a8b9f9a2c8b72627").Scan(&payload)
	if err != nil {
		t.Fatal(err)
	}
	var result seam.Result
	if err = json.Unmarshal([]byte(payload), &result); err != nil {
		t.Fatal(err)
	}
	finished := time.Date(2026, 10, 17, 14, 42, 39, 704863100, time.UTC)
	row := seam.WorkerRosterRow{}
	projectRosterTerminal(&row, &result, &finished)
	if row.State != seam.WorkerRosterHeld || row.Error == nil || row.Error.Code != "ERR-POLICY-UNAVAILABLE" || row.Error.UnderlyingCause.Type != "policy_unavailable" {
		t.Fatalf("old66 held failure did not survive roster projection: state=%q error=%#v", row.State, row.Error)
	}
}
