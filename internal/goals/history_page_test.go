package goals

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalHistoryReassemblesOversizedFullSpecAndNestedAccounting(t *testing.T) {
	s := historyTestStore(t)
	historyReceipt(t, s, "spec-command")
	spec := seam.GoalSpec{Objective: strings.Repeat("🟦 useful saved specification <&> ", 6000),
		Permissions: []string{"original permission"}, Budgets: []seam.GoalBudget{{BudgetID: "budget", Limit: "50", Kind: seam.GoalBudgetTokens, Unit: "tokens"}}}
	specJSON, _ := json.Marshal(spec)
	historyExec(t, s, `INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES('history-goal',7,'spec-command',?,'stopped','2026-10-17T00:00:00Z')`, string(specJSON))
	snapshot := seam.GoalAccountingSnapshot{SnapshotID: "snapshot", GoalID: "history-goal", GoalRevision: 7,
		Accounting: seam.GoalAccountingView{Reason: strings.Repeat("nested accounting evidence 🟦 ", 8000),
			Attempts: []seam.GoalAttemptAccounting{{OperationID: "exact-operation", Membership: seam.GoalUsageMembership{AttemptID: "exact-attempt", WorkRole: "primary"}}}}}
	snapshotJSON, _ := json.Marshal(snapshot)
	historyExec(t, s, `INSERT INTO goal_completion_accounting_snapshots(snapshot_id,goal_id,completion_receipt_id,goal_revision,evidence_fingerprint,state,created_at,accounting_json,snapshot_json) VALUES('snapshot','history-goal','spec-command',7,'fingerprint','settled','2026-10-17T00:00:00Z','{}',?)`, string(snapshotJSON))
	for section, expected := range map[seam.GoalHistorySection][]byte{seam.GoalHistorySpecs: specJSON, seam.GoalHistoryAccounting: snapshotJSON} {
		t.Run(string(section), func(t *testing.T) {
			query := historyQuery(section, 4096)
			var assembled []byte
			seen := map[string]bool{}
			pages := 0
			for {
				page := historyRead(t, s, query).History
				pages++
				for _, record := range page.Records {
					if record.RecordChanged || record.SHA256 != historyDigest(expected) || record.TotalBytes != len(expected) {
						t.Fatal("history page changed immutable record identity or dropped bytes")
					}
					if record.Fragment != nil {
						fragment := record.Fragment
						if fragment.OffsetBytes != len(assembled) || fragment.ReturnedBytes != len([]byte(fragment.Text)) || !utf8.ValidString(fragment.Text) {
							t.Fatal("fragment pagination mixed offsets or split UTF-8 text")
						}
						assembled = append(assembled, []byte(fragment.Text)...)
					} else {
						assembled = append(assembled, record.JSON...)
					}
				}
				if page.Complete {
					if page.NextCursor != "" {
						t.Fatal("complete history retained a next cursor")
					}
					break
				}
				if page.NextCursor == "" || seen[page.NextCursor] {
					t.Fatal("history failed to advance its resumable cursor")
				}
				seen[page.NextCursor], query.History.Cursor = true, page.NextCursor
			}
			if pages < 2 || string(assembled) != string(expected) || !json.Valid(assembled) {
				t.Fatal("oversized canonical specification or nested accounting was not completely retrievable")
			}
		})
	}
}

func TestGoalHistoryMutableFragmentRestartsWithExplicitChangedDigest(t *testing.T) {
	s := historyTestStore(t)
	decision := seam.GoalContinuationDecision{DecisionID: "decision", GoalID: "history-goal", GoalRevision: 7,
		Reason: strings.Repeat("original decision 🟦 ", 1000)}
	raw, _ := json.Marshal(decision)
	historyExec(t, s, `INSERT INTO goal_continuation_decisions(decision_id,goal_id,goal_revision,boundary_operation_id,request_digest,decision_json,created_at) VALUES('decision','history-goal',7,'operation','d',?,'2026-10-17T00:00:00Z')`, string(raw))
	query := historyQuery(seam.GoalHistoryDecisions, 4096)
	first := historyRead(t, s, query).History
	if len(first.Records) != 1 || first.Records[0].Fragment == nil || first.NextCursor == "" {
		t.Fatal("large mutable saved record did not provide a fragment cursor")
	}
	query.History.Cursor = first.NextCursor
	decision.Reason = strings.Repeat("updated decision 🟩 ", 1000)
	raw, _ = json.Marshal(decision)
	historyExec(t, s, `UPDATE goal_continuation_decisions SET decision_json=? WHERE decision_id='decision'`, string(raw))
	second := historyRead(t, s, query).History.Records[0]
	if !second.RecordChanged || second.SHA256 == first.Records[0].SHA256 || second.SHA256 != historyDigest(raw) || second.Fragment == nil || second.Fragment.OffsetBytes != 0 {
		t.Fatal("mutable fragment mixed record versions instead of explicitly restarting")
	}
}
