package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadTurnRoutes answers which account, payer lane and model answered each
// named turn of one conversation, from the attribution recorded when each
// attempt was admitted. The operation index serves the lookup; rows of another
// conversation are never returned. An operation with no admitted attempt is
// simply absent: the reader shows "not recorded", never a guess.
func (s *Store) ReadTurnRoutes(ctx context.Context, conversationID seam.OpaqueID, operationIDs []seam.OpaqueID) ([]seam.TurnRoute, error) {
	if conversationID == "" {
		return nil, fmt.Errorf("usage: exact conversation id required")
	}
	unique := make([]seam.OpaqueID, 0, len(operationIDs))
	seen := make(map[seam.OpaqueID]bool, len(operationIDs))
	for _, id := range operationIDs {
		if id != "" && !seen[id] && len(unique) < seam.MaxTurnRouteOperations {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return []seam.TurnRoute{}, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	args := make([]any, 0, len(unique)+1)
	args = append(args, string(conversationID))
	for _, id := range unique {
		args = append(args, string(id))
	}
	query := `SELECT operation_id,account_id,attribution_json FROM usage_attempts WHERE conversation_id=? AND operation_id IN (?` +
		strings.Repeat(",?", len(unique)-1) + `) ORDER BY operation_id,admitted_ns,attempt_id`
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byOperation := map[string]*seam.TurnRoute{}
	order := []string{}
	for rows.Next() {
		var operation, account, raw string
		if err := rows.Scan(&operation, &account, &raw); err != nil {
			return nil, err
		}
		var attribution seam.UsageAttribution
		if err := json.Unmarshal([]byte(raw), &attribution); err != nil {
			s.log.Warn("turn route attribution unreadable", "module", "usage", "operation_id", operation, "cause", "attribution_decode_failed")
			continue
		}
		turn := byOperation[operation]
		if turn == nil {
			turn = &seam.TurnRoute{OperationID: seam.OpaqueID(operation), AccountID: account}
			byOperation[operation] = turn
			order = append(order, operation)
		}
		if turn.AccountID != account {
			turn.AccountsChanged = true
		}
		turn.Attempts++
		binding := attribution.SelectedBinding
		turn.AccountID, turn.AccountLabel = account, attribution.Metadata.AccountLabel
		turn.BillingLaneID, turn.IntendedClass = attribution.Metadata.BillingLaneID, attribution.Metadata.IntendedClass
		turn.ModelBindingID, turn.VendorModelID = string(binding.ModelBindingID), binding.VendorModelID
		turn.RouteTypeID, turn.ExecutionMode = string(binding.RouteTypeID), binding.ExecutionMode
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]seam.TurnRoute, 0, len(order))
	for _, operation := range order {
		out = append(out, *byOperation[operation])
	}
	return out, nil
}

var _ seam.TurnRouteReader = (*Store)(nil)
