package conversation

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	_ "modernc.org/sqlite"
)

type liveControlAuthorityDB struct{ db *sql.DB }

func (r liveControlAuthorityDB) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return r.db.QueryRowContext(ctx, query, args...)
}

func TestReadWorkProducerAuthoritySeparatesChildAndWake(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE work_origins (
		work_origin_id TEXT PRIMARY KEY, origin_kind TEXT NOT NULL, producer_kind TEXT NOT NULL,
		resource_id TEXT NOT NULL, principal_id TEXT NOT NULL, standing_agent_id TEXT NOT NULL,
		producer_conversation_id TEXT NOT NULL, operation_id TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ id, originKind string }{
		{"child-origin", "child"}, {"wake-origin", "wake"}, {"corrupt-origin", "future"},
	} {
		_, err = db.Exec(`INSERT INTO work_origins(work_origin_id,origin_kind,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,operation_id)
			VALUES(?,?,?,?,?,?,?,?)`, row.id, row.originKind, "dag.run", "run-1", "principal-1", "agent-1", "conversation-1", "op-1")
		if err != nil {
			t.Fatal(err)
		}
	}
	producer := seam.WorkProducerIdentity{Kind: "dag.run", ResourceID: "run-1", PrincipalID: "principal-1", StandingAgentID: "agent-1", ConversationID: "conversation-1"}
	reader := liveControlAuthorityDB{db: db}
	for _, want := range []struct {
		id, originKind string
	}{
		{"child-origin", "child"}, {"wake-origin", "wake"},
	} {
		kind, gotOriginKind, err := readWorkProducerAuthority(context.Background(), reader, seam.OpaqueID(want.id), "op-1", producer)
		if err != nil || kind != "dag.run" || gotOriginKind != want.originKind {
			t.Fatalf("origin %s: kind=%q origin_kind=%q err=%v", want.id, kind, gotOriginKind, err)
		}
	}
	_, _, err = readWorkProducerAuthority(context.Background(), reader, "corrupt-origin", "op-1", producer)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "live_control_work_origin_kind" {
		t.Fatalf("corrupt origin kind error = %v", err)
	}
}

func TestRequiresDAGWorkerQualifierOnlyForDAGChild(t *testing.T) {
	for _, tc := range []struct {
		producerKind, originKind string
		want                     bool
	}{
		{"dag.run", "child", true},
		{"dag.run", "wake", false},
		{"message", "child", false},
		{"message", "wake", false},
		{"dag.run", "future", false},
	} {
		if got := requiresDAGWorkerQualifier(tc.producerKind, tc.originKind); got != tc.want {
			t.Errorf("requiresDAGWorkerQualifier(%q, %q) = %v, want %v", tc.producerKind, tc.originKind, got, tc.want)
		}
	}
}
