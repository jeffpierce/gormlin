package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) GoalControlEventsForInboxItems(ctx context.Context, ids []seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	ids = uniqueControlIDs(ids)
	if len(ids) == 0 {
		return []seam.GoalControlEvent{}, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	marks := placeholders(len(ids))
	args := controlIDArgs(ids)
	query := `SELECT DISTINCT d.decision_json FROM goal_continuation_decisions d
		WHERE d.decision_id IN (
			SELECT decision_id FROM goal_continuation_inbox_bindings WHERE inbox_item_id IN (` + marks + `)
			UNION SELECT d2.decision_id FROM goal_continuation_decisions d2,
			json_each(d2.decision_json,'$.existing_inbox_items') x WHERE x.value IN (` + marks + `))`
	rows, err := tx.Query(ctx, query, append(args, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	decisions, err := readControlDecisions(rows)
	if err != nil {
		return nil, err
	}
	events, err := buildControlEvents(ctx, tx, decisions)
	if err != nil {
		return nil, err
	}
	requested := make(map[seam.OpaqueID]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	filtered := events[:0]
	for _, event := range events {
		matched := false
		for _, id := range event.InboxItemIDs {
			if requested[id] {
				matched = true
				break
			}
		}
		if matched {
			filtered = append(filtered, event)
		}
	}
	sortControlEvents(filtered)
	return filtered, nil
}

func (s *Store) GoalControlEventsForOperation(ctx context.Context, operation seam.OpaqueID) ([]seam.GoalControlEvent, error) {
	if operation == "" {
		return nil, fmt.Errorf("goals: exact operation id required")
	}
	all, err := s.GoalControlEventsForOperations(ctx, []seam.OpaqueID{operation})
	return all[operation], err
}

func (s *Store) GoalControlEventsForOperations(ctx context.Context, operations []seam.OpaqueID) (map[seam.OpaqueID][]seam.GoalControlEvent, error) {
	operations = uniqueControlIDs(operations)
	result := make(map[seam.OpaqueID][]seam.GoalControlEvent, len(operations))
	for _, id := range operations {
		result[id] = []seam.GoalControlEvent{}
	}
	if len(operations) == 0 {
		return result, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT decision_json FROM goal_continuation_decisions
		WHERE json_extract(decision_json,'$.admission.operation_id') IN (`+placeholders(len(operations))+`)`, controlIDArgs(operations)...)
	if err != nil {
		return nil, err
	}
	decisions, err := readControlDecisions(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	events, err := buildControlEvents(ctx, tx, decisions)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if event.Admission != nil {
			result[event.Admission.OperationID] = append(result[event.Admission.OperationID], event)
		}
	}
	for _, id := range operations {
		sortControlEvents(result[id])
	}
	return result, nil
}

func buildControlEvents(ctx context.Context, tx *ledger.ReadTx, decisions []seam.GoalContinuationDecision) ([]seam.GoalControlEvent, error) {
	commandIDs := make([]seam.OpaqueID, 0, len(decisions))
	for _, d := range decisions {
		if d.BoundaryCommandID != "" {
			commandIDs = append(commandIDs, d.BoundaryCommandID)
		}
	}
	receipts, err := controlReceipts(ctx, tx, uniqueControlIDs(commandIDs))
	if err != nil {
		return nil, err
	}
	events := make([]seam.GoalControlEvent, 0, len(decisions))
	for _, d := range decisions {
		items := decisionInboxIDs(d)
		if d.BoundaryCommandID != "" {
			r, ok := receipts[d.BoundaryCommandID]
			if !ok || r.GoalID != d.GoalID || r.CommandID != d.BoundaryCommandID {
				continue
			}
			kind, eligible := controlCommandKind(r)
			if !eligible || len(items) == 0 {
				continue
			}
			view := controlReceiptView(r)
			events = append(events, seam.GoalControlEvent{Kind: kind, GoalID: r.GoalID, GoalRevision: d.GoalRevision,
				DecisionID: d.DecisionID, InboxItemIDs: items, BoundaryCommandID: d.BoundaryCommandID,
				CommandReceipt: &view, Admission: cloneAdmission(d.Admission)})
			continue
		}
		if d.BoundaryOperationID == "" || len(items) == 0 ||
			(d.Outcome != seam.GoalBoundaryContinueReady && d.Outcome != seam.GoalBoundaryJoinInbox) {
			continue
		}
		events = append(events, seam.GoalControlEvent{Kind: seam.GoalControlAutomaticContinuation, GoalID: d.GoalID,
			GoalRevision: d.GoalRevision, DecisionID: d.DecisionID, InboxItemIDs: items,
			BoundaryOperationID: d.BoundaryOperationID, Admission: cloneAdmission(d.Admission)})
	}
	return events, nil
}

func controlCommandKind(r seam.GoalReceipt) (seam.GoalControlEventKind, bool) {
	switch r.Action {
	case seam.GoalCreate:
		if r.Actor == seam.GoalActorOperator || (r.Actor == seam.GoalActorPrimaryAgent && r.SourceHumanMessage != "") {
			return seam.GoalControlCreated, true
		}
	case seam.GoalResume:
		if r.Actor == seam.GoalActorOperator || (r.Actor == seam.GoalActorPrimaryAgent && r.SourceHumanMessage != "") {
			return seam.GoalControlResumed, true
		}
	case seam.GoalRevise:
		if r.Actor == seam.GoalActorOperator || (r.Actor == seam.GoalActorPrimaryAgent && r.SourceHumanMessage != "") {
			return seam.GoalControlRevised, true
		}
	case seam.GoalProgressAction:
		if r.Actor == seam.GoalActorOperator || r.Actor == seam.GoalActorPrimaryAgent {
			return seam.GoalControlProgressed, true
		}
	}
	return "", false
}

func controlReceiptView(r seam.GoalReceipt) seam.GoalControlCommandReceipt {
	return seam.GoalControlCommandReceipt{ReceiptID: r.ReceiptID, CommandID: r.CommandID, GoalID: r.GoalID,
		Revision: r.Revision, Action: r.Action, Actor: r.Actor, SourceHumanMessageID: r.SourceHumanMessage}
}

func decisionInboxIDs(d seam.GoalContinuationDecision) []seam.OpaqueID {
	items := append([]seam.OpaqueID(nil), d.ExistingInboxItems...)
	if d.InboxBinding != nil {
		items = append(items, d.InboxBinding.InboxItemID)
	}
	if d.Admission != nil {
		items = append(items, d.Admission.InboxItemID)
	}
	return uniqueControlIDs(items)
}

func controlReceipts(ctx context.Context, tx *ledger.ReadTx, ids []seam.OpaqueID) (map[seam.OpaqueID]seam.GoalReceipt, error) {
	out := make(map[seam.OpaqueID]seam.GoalReceipt, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT command_id,receipt_json FROM goal_commands WHERE command_id IN (`+placeholders(len(ids))+`)`, controlIDArgs(ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		var receipt seam.GoalReceipt
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
			return nil, err
		}
		if receipt.CommandID != seam.OpaqueID(id) || receipt.ReceiptID == "" || receipt.GoalID == "" {
			return nil, fmt.Errorf("goals: saved control receipt has invalid identity")
		}
		out[receipt.CommandID] = receipt
	}
	return out, rows.Err()
}

func readControlDecisions(rows *sql.Rows) ([]seam.GoalContinuationDecision, error) {
	defer rows.Close()
	out := []seam.GoalContinuationDecision{}
	for rows.Next() {
		var raw string
		var d seam.GoalContinuationDecision
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return nil, err
		}
		if d.DecisionID == "" || d.GoalID == "" {
			return nil, fmt.Errorf("goals: saved continuation decision has invalid identity")
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func cloneAdmission(a *seam.GoalContinuationAdmission) *seam.GoalContinuationAdmission {
	if a == nil {
		return nil
	}
	copy := *a
	return &copy
}

func uniqueControlIDs(ids []seam.OpaqueID) []seam.OpaqueID {
	seen := make(map[seam.OpaqueID]bool, len(ids))
	out := make([]seam.OpaqueID, 0, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func placeholders(count int) string {
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

func controlIDArgs(ids []seam.OpaqueID) []any {
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, string(id))
	}
	return args
}

func sortControlEvents(events []seam.GoalControlEvent) {
	sort.Slice(events, func(i, j int) bool {
		if events[i].GoalID != events[j].GoalID {
			return events[i].GoalID < events[j].GoalID
		}
		return events[i].DecisionID < events[j].DecisionID
	})
}

var _ seam.GoalControlEventAuthority = (*Store)(nil)
