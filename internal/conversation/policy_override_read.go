package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func readPolicyOverridesTx(ctx context.Context, q policyRulingQueryer, operationID seam.OpaqueID) ([]seam.PolicyRuleOverride, error) {
	rows, err := q.Query(ctx, `SELECT kind,policy_id,ruling_command_id,config_command_id,config_revision,rule_json
		FROM conversation_policy_overrides WHERE operation_id=? ORDER BY kind,policy_id`, string(operationID))
	if err != nil {
		return nil, err
	}
	var overrides []seam.PolicyRuleOverride
	for rows.Next() {
		var kind, policyID, revision, raw string
		var override seam.PolicyRuleOverride
		if err = rows.Scan(&kind, &policyID, &override.RulingCommandID, &override.ConfigCommandID, &revision, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		if err = json.Unmarshal([]byte(revision), &override.ConfigRevision); err != nil {
			rows.Close()
			return nil, policyParkMalformed("policy_override_revision_invalid", err)
		}
		if kind == "count" {
			override.CountRule = &seam.RequestLimitRule{}
			err = json.Unmarshal([]byte(raw), override.CountRule)
			if override.CountRule.PolicyID != policyID {
				err = policyParkMalformed("policy_override_id_mismatch", nil)
			}
		} else if kind == "time" {
			override.TimeRule = &seam.TimeLimitRule{}
			err = json.Unmarshal([]byte(raw), override.TimeRule)
			if override.TimeRule.PolicyID != policyID {
				err = policyParkMalformed("policy_override_id_mismatch", nil)
			}
		} else if kind == "money" {
			override.MoneyRule = &seam.MoneyLimitRule{}
			err = json.Unmarshal([]byte(raw), override.MoneyRule)
			if override.MoneyRule.PolicyID != policyID {
				err = policyParkMalformed("policy_override_id_mismatch", nil)
			}
		} else {
			err = policyParkMalformed("policy_override_kind_invalid", nil)
		}
		if err != nil {
			rows.Close()
			return nil, err
		}
		overrides = append(overrides, override)
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	for _, override := range overrides {
		if err = qualifyPolicyOverrideSource(ctx, q, operationID, override); err != nil {
			return nil, err
		}
	}
	return overrides, nil
}

// This reads immutable ruling/config sources directly, without recursively
// walking historical park readers through their attempt authorizations.
func qualifyPolicyOverrideSource(ctx context.Context, q policyRulingQueryer, operationID seam.OpaqueID, override seam.PolicyRuleOverride) error {
	var principal, parkID, op, action, digest, commandRaw, ownerRaw, configID, receiptID string
	err := q.QueryRow(ctx, `SELECT principal_id,park_id,operation_id,action,request_digest,command_json,owner_json,config_command_id,config_receipt_id
		FROM conversation_policy_rulings WHERE command_id=?`, string(override.RulingCommandID)).Scan(
		&principal, &parkID, &op, &action, &digest, &commandRaw, &ownerRaw, &configID, &receiptID)
	if err != nil {
		return err
	}
	var command seam.PolicyParkRulingCommand
	var owner policyParkOwner
	if op != string(operationID) || action != string(seam.PolicyParkRaise) || configID != string(override.ConfigCommandID) || receiptID == "" ||
		json.Unmarshal([]byte(commandRaw), &command) != nil || json.Unmarshal([]byte(ownerRaw), &owner) != nil ||
		command.CommandID != override.RulingCommandID || command.ParkID != seam.OpaqueID(parkID) || command.Action != seam.PolicyParkRaise ||
		owner.OperationID != operationID || owner.PrincipalID != seam.OpaqueID(principal) || owner.Endpoint.PrincipalID != owner.PrincipalID {
		return policyParkMalformed("policy_override_ruling_mismatch", nil)
	}
	if err = validatePolicyRulingCommand(command); err != nil {
		return err
	}
	actualDigest, _, err := policyRulingCommandDigest(owner.PrincipalID, command)
	if err != nil || actualDigest != digest {
		return policyParkMalformed("policy_override_ruling_digest", err)
	}
	endpoint := owner.Endpoint
	cfgCommand := seam.ConfigApplyCommand{CommandID: override.ConfigCommandID, ExpectedRevision: command.ObservedConfigRevision,
		Patch: *command.Raise, Source: "policy_park_ruling", Endpoint: &endpoint}
	receipt, actual, err := config.ReadPolicyRulingReceipt(ctx, q, cfgCommand)
	if err != nil {
		return err
	}
	if actual == nil || receipt.Outcome != "applied" || string(receipt.ReceiptID) != receiptID {
		return policyParkMalformed("policy_override_config_not_applied", nil)
	}
	actual.RulingCommandID = override.RulingCommandID
	if !sameJSON(*actual, override) {
		return policyParkMalformed("policy_override_rule_source_mismatch", nil)
	}
	return nil
}

func qualifiedPolicyRevision(view seam.UsageAttemptView, revision seam.ConfigRevision, policyID, kind string) bool {
	if sameJSON(revision, view.Attribution.ConfigRevision) {
		return true
	}
	auth := view.PolicyAuthorization
	if auth == nil || auth.SourceParkID == "" || auth.RulingCommandID == "" || !validPolicyBoundaryDigest(auth.BoundaryDigest) {
		return false
	}
	for _, override := range auth.Overrides {
		matches := kind == "count" && override.CountRule != nil && override.CountRule.PolicyID == policyID ||
			kind == "time" && override.TimeRule != nil && override.TimeRule.PolicyID == policyID ||
			kind == "money" && override.MoneyRule != nil && override.MoneyRule.PolicyID == policyID
		if matches && sameJSON(revision, override.ConfigRevision) {
			return true
		}
	}
	return false
}

func qualifyRetainedPolicyOverrides(ctx context.Context, q policyParkQueryer, view seam.UsageAttemptView) error {
	if view.PolicyAuthorization == nil {
		return nil
	}
	reader, ok := q.(policyRulingQueryer)
	if !ok {
		return policyParkMalformed("policy_override_reader_unavailable", nil)
	}
	for _, override := range view.PolicyAuthorization.Overrides {
		if err := qualifyPolicyOverrideSource(ctx, reader, view.Attribution.OperationID, override); err != nil {
			return err
		}
	}
	return nil
}
