package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompletePolicyParkRaise attaches the config authority's actual receipt to a
// previously persisted Raise intent. It never applies configuration itself.
func (s *Store) CompletePolicyParkRaise(ctx context.Context, principal, commandID seam.OpaqueID) (seam.PolicyParkRulingReceipt, error) {
	var zero seam.PolicyParkRulingReceipt
	if s == nil || s.ledger == nil || !s.policyParksEnabled || principal == "" || commandID == "" {
		return zero, journalError(seam.CodePolicyUnavailable, "policy_ruling_raise_unavailable", "Policy park ruling completion is unavailable.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	ruling, err := readPolicyRulingTx(ctx, tx, principal, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, catalogError(seam.CodeConversationMissing, "policy_ruling_missing", "The policy park ruling is no longer available.")
	}
	if err != nil {
		return zero, err
	}
	if ruling.receipt.Action != seam.PolicyParkRaise || ruling.command.Raise == nil || ruling.receipt.ConfigCommandID == "" {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_source_invalid", "The retained ruling is not a valid Raise action.")
	}
	work := policyRulingWork(ruling)
	if work.ConfigCommand == nil {
		return zero, policyParkMalformed("policy_ruling_config_command_missing", nil)
	}
	actual, override, err := config.ReadPolicyRulingReceipt(ctx, tx, *work.ConfigCommand)
	if err != nil {
		return zero, err
	}
	if actual.CommandID != work.ConfigCommand.CommandID || actual.ReceiptID == "" ||
		(actual.Outcome != "applied" && actual.Outcome != "rejected") {
		return zero, policyParkMalformed("policy_ruling_config_receipt_invalid", nil)
	}
	if ruling.receipt.ConfigReceipt != nil && ruling.receipt.ConfigReceipt.ReceiptID != actual.ReceiptID {
		return zero, policyParkMalformed("policy_ruling_config_receipt_conflict", nil)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if ruling.receipt.State == "pending" {
		if actual.Outcome == "rejected" {
			if override != nil {
				return zero, policyParkMalformed("rejected_policy_ruling_has_override", nil)
			}
			result, updateErr := tx.Exec(ctx, `UPDATE conversation_policy_rulings SET state='failed',cause='config_rejected',config_receipt_id=?,updated_at=? WHERE command_id=? AND state='pending' AND (config_receipt_id IS NULL OR config_receipt_id=?)`,
				string(actual.ReceiptID), now, string(commandID), string(actual.ReceiptID))
			if updateErr != nil {
				return zero, updateErr
			}
			if err = requireOneRulingUpdate(result); err != nil {
				return zero, err
			}
		} else {
			if actual.ResultingRevision == nil || override == nil {
				return zero, policyParkMalformed("applied_policy_ruling_source_incomplete", nil)
			}
			park, _, owner, qualifyErr := readQualifiedRulingPark(ctx, tx, ruling.receipt.ParkID, principal)
			if qualifyErr != nil {
				return zero, qualifyErr
			}
			if park.OperationID != ruling.receipt.OperationID || park.State != "parked" || !sameJSON(owner, ruling.owner) {
				return zero, policyParkMalformed("policy_ruling_active_park_changed", nil)
			}
			if err = retainPolicyRuleOverride(ctx, tx, ruling.receipt.OperationID, commandID, actual, *override); err != nil {
				return zero, err
			}
			parkResult, updateErr := tx.Exec(ctx, `UPDATE conversation_policy_parks SET state='ready',revision=revision+1,updated_at=? WHERE park_id=? AND operation_id=? AND state='parked'`,
				now, string(ruling.receipt.ParkID), string(ruling.receipt.OperationID))
			if updateErr != nil {
				return zero, updateErr
			}
			if err = requireOneRulingUpdate(parkResult); err != nil {
				return zero, err
			}
			result, updateErr := tx.Exec(ctx, `UPDATE conversation_policy_rulings SET state='ready',config_receipt_id=?,updated_at=? WHERE command_id=? AND state='pending' AND (config_receipt_id IS NULL OR config_receipt_id=?)`,
				string(actual.ReceiptID), now, string(commandID), string(actual.ReceiptID))
			if updateErr != nil {
				return zero, updateErr
			}
			if err = requireOneRulingUpdate(result); err != nil {
				return zero, err
			}
		}
	} else if ruling.receipt.ConfigReceipt == nil {
		result, updateErr := tx.Exec(ctx, `UPDATE conversation_policy_rulings SET config_receipt_id=?,updated_at=? WHERE command_id=? AND (config_receipt_id IS NULL OR config_receipt_id=?)`,
			string(actual.ReceiptID), now, string(commandID), string(actual.ReceiptID))
		if updateErr != nil {
			return zero, updateErr
		}
		if err = requireOneRulingUpdate(result); err != nil {
			return zero, err
		}
	} else if ruling.receipt.ConfigReceipt.ReceiptID != actual.ReceiptID {
		return zero, policyParkMalformed("policy_ruling_config_receipt_conflict", nil)
	}
	updated, err := readPolicyRulingTx(ctx, tx, principal, commandID)
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	s.log.Info("conversation.policy_park.raise_completed", "module", "conversation", "receipt", true,
		"command_id", commandID, "park_id", updated.receipt.ParkID, "operation_id", updated.receipt.OperationID,
		"config_command_id", updated.receipt.ConfigCommandID, "config_receipt_id", actual.ReceiptID,
		"config_outcome", actual.Outcome, "ruling_state", updated.receipt.State)
	return updated.receipt, nil
}

func retainPolicyRuleOverride(ctx context.Context, tx *ledger.WriteTx, operationID, commandID seam.OpaqueID, receipt seam.ConfigApplyReceipt, override seam.PolicyRuleOverride) error {
	if receipt.ResultingRevision == nil || override.ConfigCommandID != receipt.CommandID || override.ConfigRevision.String() != strconv.FormatUint(*receipt.ResultingRevision, 10) {
		return policyParkMalformed("policy_ruling_override_receipt_mismatch", nil)
	}
	override.RulingCommandID = commandID
	var kind, policyID string
	var rule any
	if policyOverrideRuleCount(override) != 1 {
		return policyParkMalformed("policy_ruling_override_shape_invalid", nil)
	}
	if override.CountRule != nil {
		kind, policyID, rule = "count", override.CountRule.PolicyID, override.CountRule
	} else if override.TimeRule != nil {
		kind, policyID, rule = "time", override.TimeRule.PolicyID, override.TimeRule
	} else {
		kind, policyID, rule = "money", override.MoneyRule.PolicyID, override.MoneyRule
	}
	if policyID == "" {
		return policyParkMalformed("policy_ruling_override_identity_invalid", nil)
	}
	raw, err := json.Marshal(rule)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_policy_overrides(operation_id,kind,policy_id,ruling_command_id,config_command_id,config_revision,rule_json)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(operation_id,kind,policy_id) DO UPDATE SET ruling_command_id=excluded.ruling_command_id,
		config_command_id=excluded.config_command_id,config_revision=excluded.config_revision,rule_json=excluded.rule_json`,
		string(operationID), kind, policyID, string(commandID), string(receipt.CommandID), override.ConfigRevision.String(), string(raw))
	return err
}

func policyOverrideRuleCount(override seam.PolicyRuleOverride) int {
	count := 0
	for _, present := range []bool{override.CountRule != nil, override.TimeRule != nil, override.MoneyRule != nil} {
		if present {
			count++
		}
	}
	return count
}

func requireOneRulingUpdate(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return policyParkMalformed("policy_ruling_state_changed", nil)
	}
	return nil
}
