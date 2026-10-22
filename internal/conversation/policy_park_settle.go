package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func settlePolicyParksTx(ctx context.Context, tx *ledger.WriteTx, operationID, outcome string) error {
	if operationID == "" || outcome == "" || len(outcome) > 64 {
		return policyParkMalformed("policy_park_terminal_identity_invalid", nil)
	}
	hasParks, hasRulings, err := policyParkSchemaTx(ctx, tx)
	if err != nil {
		return err
	}
	if !hasParks {
		return nil
	}
	var dispatchState string
	var active int
	err = tx.QueryRow(ctx, `SELECT state,active FROM dispatch_intents WHERE operation_id=?`, operationID).Scan(&dispatchState, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return policyParkMalformed("policy_park_terminal_dispatch_missing", err)
	}
	if err != nil {
		return err
	}
	// A protected recovery result may have fenced this writer before terminal
	// ownership. Never make that different source's park outcome compete.
	if dispatchState != outcome || active != 0 {
		return nil
	}
	var parkID, principal, parkOperation, parkState string
	err = tx.QueryRow(ctx, `SELECT park_id,principal_id,operation_id,state FROM conversation_policy_parks
		WHERE operation_id=? AND state IN `+activePolicyParkStatesSQL, operationID).Scan(&parkID, &principal, &parkOperation, &parkState)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if parkOperation != operationID || !policyParkIsActive(parkState) || principal == "" {
		return policyParkMalformed("policy_park_terminal_row_invalid", nil)
	}
	var catalogPrincipal string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&catalogPrincipal); err != nil {
		return err
	}
	if catalogPrincipal != principal {
		return policyParkMalformed("policy_park_terminal_principal_mismatch", nil)
	}
	owner, sourceOperation, _, err := verifyHistoricalPolicyPark(ctx, tx, seam.OpaqueID(parkID), seam.OpaqueID(principal))
	if err != nil {
		return err
	}
	if sourceOperation != seam.OpaqueID(operationID) || owner.OperationID != sourceOperation {
		return policyParkMalformed("policy_park_terminal_source_mismatch", nil)
	}
	parkTerminal := "settled"
	if outcome == string(seam.OutcomeCancelled) {
		parkTerminal = "cancelled"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.Exec(ctx, `UPDATE conversation_policy_parks SET state=?,terminal_outcome=?,revision=revision+1,updated_at=?
		WHERE park_id=? AND operation_id=? AND state=?`, parkTerminal, outcome, now, parkID, operationID, parkState)
	if err != nil {
		return err
	}
	if err = requireOneRulingUpdate(result); err != nil {
		return err
	}
	if !hasRulings {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT command_id,state FROM conversation_policy_rulings WHERE operation_id=? AND park_id=?
		AND state IN ('pending','ready','resuming','cancel_requested') ORDER BY command_id`, operationID, parkID)
	if err != nil {
		return err
	}
	type rulingState struct {
		id    seam.OpaqueID
		state string
	}
	var rulings []rulingState
	for rows.Next() {
		var item rulingState
		if err = rows.Scan(&item.id, &item.state); err != nil {
			rows.Close()
			return err
		}
		rulings = append(rulings, item)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	rulingTerminal := "settled"
	if outcome == string(seam.OutcomeCancelled) {
		rulingTerminal = "cancelled"
	}
	for _, item := range rulings {
		ruling, readErr := readPolicyRulingTx(ctx, tx, seam.OpaqueID(principal), item.id)
		if readErr != nil {
			return readErr
		}
		if ruling.receipt.OperationID != seam.OpaqueID(operationID) || ruling.receipt.ParkID != seam.OpaqueID(parkID) || ruling.receipt.State != item.state {
			return policyParkMalformed("policy_ruling_terminal_source_mismatch", nil)
		}
		result, updateErr := tx.Exec(ctx, `UPDATE conversation_policy_rulings SET state=?,terminal_outcome=?,cause=?,updated_at=?
			WHERE command_id=? AND operation_id=? AND park_id=? AND state=?`, rulingTerminal, outcome, outcome, now,
			string(item.id), operationID, parkID, item.state)
		if updateErr != nil {
			return updateErr
		}
		if err = requireOneRulingUpdate(result); err != nil {
			return err
		}
	}
	return nil
}

func policyParkSchemaTx(ctx context.Context, tx *ledger.WriteTx) (bool, bool, error) {
	rows, err := tx.Query(ctx, `SELECT version,name FROM ledger_migrations WHERE version IN (104,105) ORDER BY version`)
	if err != nil {
		return false, false, fmt.Errorf("read policy park migration state: %w", err)
	}
	seen := map[int]string{}
	for rows.Next() {
		var version int
		var name string
		if err = rows.Scan(&version, &name); err != nil {
			rows.Close()
			return false, false, err
		}
		seen[version] = name
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return false, false, err
	}
	if closeErr != nil {
		return false, false, closeErr
	}
	park, hasPark := seen[104]
	ruling, hasRuling := seen[105]
	if !hasPark && !hasRuling {
		return false, false, nil
	}
	if hasPark && park != "conversation-policy-parks" || hasRuling && ruling != "conversation-policy-rulings" || hasRuling && !hasPark {
		return false, false, fmt.Errorf("conversation policy park migration identity mismatch")
	}
	return hasPark, hasRuling, nil
}
