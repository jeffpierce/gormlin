package goalefficiency

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const owner = "goal-efficiency"
const timeFormat = time.RFC3339Nano

type Service struct {
	ledger   *ledger.Ledger
	goals    seam.GoalAuthority
	specs    seam.GoalSpecRevisionReader
	receipts seam.GoalCompletionReceiptReader
}

func New(l *ledger.Ledger, goals seam.GoalAuthority, specs seam.GoalSpecRevisionReader, receipts seam.GoalCompletionReceiptReader) *Service {
	return &Service{ledger: l, goals: goals, specs: specs, receipts: receipts}
}

func Migration() ledger.Migration {
	return ledger.Migration{Version: 87, Name: "goal-efficiency-authority", SQL: []string{
		`CREATE TABLE goal_efficiency_meta (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL)`,
		`INSERT INTO goal_efficiency_meta(singleton,revision) VALUES(1,0)`,
		`CREATE TABLE goal_efficiency_rubrics (rubric_id TEXT NOT NULL, version INTEGER NOT NULL, principal_id TEXT NOT NULL, command_id TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL, record_json TEXT NOT NULL, PRIMARY KEY(rubric_id,version))`,
		`CREATE TABLE goal_efficiency_acceptances (acceptance_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, goal_id TEXT NOT NULL, command_id TEXT NOT NULL UNIQUE, action TEXT NOT NULL, related_acceptance_id TEXT NOT NULL DEFAULT '', supersedes_acceptance_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, record_json TEXT NOT NULL)`,
		`CREATE INDEX goal_efficiency_acceptance_scope ON goal_efficiency_acceptances(principal_id,goal_id,created_at,acceptance_id)`,
		`CREATE TABLE goal_efficiency_assessments (assessment_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, goal_id TEXT NOT NULL, command_id TEXT NOT NULL UNIQUE, acceptance_id TEXT NOT NULL, rubric_id TEXT NOT NULL, rubric_version INTEGER NOT NULL, created_at TEXT NOT NULL, record_json TEXT NOT NULL)`,
		`CREATE INDEX goal_efficiency_assessment_scope ON goal_efficiency_assessments(principal_id,goal_id,created_at,assessment_id)`,
	}}
}

func (s *Service) ready() error {
	if s == nil || s.ledger == nil || s.goals == nil || s.specs == nil || s.receipts == nil {
		return fmt.Errorf("goal efficiency authority unavailable")
	}
	return nil
}

func marshal(value any) (string, error) {
	data, err := json.Marshal(value)
	return string(data), err
}

func now() time.Time { return time.Now().UTC() }

func nextRevision(ctx context.Context, tx *ledger.WriteTx) (uint64, error) {
	var rev uint64
	if _, err := tx.Exec(ctx, "UPDATE goal_efficiency_meta SET revision=revision+1 WHERE singleton=1"); err != nil {
		return 0, err
	}
	err := tx.QueryRow(ctx, "SELECT revision FROM goal_efficiency_meta WHERE singleton=1").Scan(&rev)
	return rev, err
}
