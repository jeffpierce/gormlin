package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type goalHistorySource struct {
	section                                        seam.GoalHistorySection
	table, goalWhere, id, stamp, revision, payload string
}

// SQL fragments are host constants. Request strings never become identifiers.
var goalHistorySources = []goalHistorySource{
	{seam.GoalHistorySpecs, "goal_revisions", "goal_id=?", "CAST(revision AS TEXT)", "created_at", "revision", "spec_json"},
	{seam.GoalHistoryReceipts, "goal_commands", "goal_id=?", "receipt_id", "created_at", "COALESCE(json_extract(receipt_json,'$.revision'),0)", "receipt_json"},
	{seam.GoalHistoryProgress, "goal_progress", "goal_id=?", "CAST(sequence AS TEXT)", "created_at", "revision", "progress_json"},
	{seam.GoalHistoryDecisions, "goal_continuation_decisions", "goal_id=?", "decision_id", "created_at", "goal_revision", "decision_json"},
	{seam.GoalHistoryRecovery, "goal_continuation_recovery_observations", "decision_id IN (SELECT decision_id FROM goal_continuation_decisions WHERE goal_id=?)", "observation_key", "observed_at", "0", "observation_json"},
	{seam.GoalHistoryBudgets, "goal_budget_observations", "goal_id=?", "json_array(budget_id,observed_at)", "observed_at", "0", "observation_json"},
	{seam.GoalHistoryMemberships, "goal_usage_memberships", "goal_id=?", "attempt_id", "linked_at", "goal_revision",
		"json_object('attempt_id',attempt_id,'goal_revision',goal_revision,'work_role',work_role,'linked_at',linked_at)"},
	{seam.GoalHistoryUnallocated, "goal_usage_unallocated", "goal_id=?", "attempt_id", "observed_at", "0",
		"json_object('attempt_id',attempt_id,'reason',reason,'observed_at',observed_at)"},
	{seam.GoalHistoryChildren, "goal_child_origins", "goal_id=?", "work_origin_id", "linked_at", "goal_revision",
		"json_object('work_origin_id',work_origin_id,'goal_revision',goal_revision,'parent_operation_id',parent_operation_id,'state',state,'linked_at',linked_at,'observed_at',observed_at)"},
	{seam.GoalHistoryCancels, "goal_cancellation_observations", "goal_id=?", "operation_id", "observed_at", "0",
		"json_object('operation_id',operation_id,'state',state,'cause',cause,'observed_at',observed_at)"},
	{seam.GoalHistoryAccounting, "goal_completion_accounting_snapshots", "goal_id=?", "snapshot_id", "created_at", "goal_revision", "snapshot_json"},
}

func historySources(section seam.GoalHistorySection) ([]goalHistorySource, error) {
	if section == seam.GoalHistoryAll {
		var selected []goalHistorySource
		for _, kind := range seam.GoalHistorySections()[1:] {
			source, err := historySources(kind)
			if err != nil {
				return nil, err
			}
			selected = append(selected, source[0])
		}
		return selected, nil
	}
	for _, source := range goalHistorySources {
		if source.section == section {
			return []goalHistorySource{source}, nil
		}
	}
	return nil, fmt.Errorf("goals: unknown history section %q; use an available_sections value", section)
}

type goalHistoryRow struct {
	rowID  int64
	record seam.GoalHistoryRecord
}

func readHistoryRow(ctx context.Context, tx *ledger.ReadTx, source goalHistorySource,
	goal seam.OpaqueID, upper, before, exact int64) (*goalHistoryRow, error) {
	query := "SELECT rowid," + source.id + "," + source.stamp + "," + source.revision + "," + source.payload +
		" FROM " + source.table + " WHERE " + source.goalWhere + " AND rowid<=? AND (?=0 OR rowid<?) AND (?=0 OR rowid=?) ORDER BY rowid DESC LIMIT 1"
	var row goalHistoryRow
	var raw string
	err := tx.QueryRow(ctx, query, goal, upper, before, before, exact, exact).Scan(
		&row.rowID, &row.record.RecordID, &row.record.RecordedAt, &row.record.GoalRevision, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("goals: read %s history: %w", source.section, err)
	}
	encoded, err := json.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, fmt.Errorf("goals: %s record %s contains invalid saved JSON", source.section, row.record.RecordID)
	}
	row.record.Section, row.record.JSON = source.section, encoded
	row.record.TotalBytes, row.record.SHA256 = len(encoded), historyDigest(encoded)
	return &row, nil
}
