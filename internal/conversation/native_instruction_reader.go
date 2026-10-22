package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type committedHeadReceipt struct {
	generation     int64
	standingAgent  string
	operationID    string
	configRevision int64
	receiptID      string
	raw            string
}

func readNativeLegacyDefinitions(ctx context.Context, tx *ledger.ReadTx, conversationID string, current committedHeadReceipt, receipt seam.Receipt, out *seam.ContinuationSnapshot) error {
	if errText := validateCommittedReceipt(conversationID, current.standingAgent, current.operationID, current.configRevision, current.receiptID, receipt); errText != "" {
		setLegacyInstructionError(out, errText)
		return nil
	}
	if receipt.ProviderSession != nil && receipt.ProviderSession.StandingInstructions != nil {
		if receipt.NativeHome.IsZero() || receipt.ProviderSession.ProviderSessionID == "" {
			setLegacyInstructionError(out, "native legacy attribution: current native provider session is missing")
			return nil
		}
		if err := receipt.NativeHome.Validate(); err != nil {
			setLegacyInstructionError(out, "native legacy attribution: current native home is malformed")
			return nil
		}
		refs, errText := validateNativeInstructionState(*receipt.ProviderSession.StandingInstructions, current.standingAgent)
		if errText != "" {
			setLegacyInstructionError(out, errText)
			return nil
		}
		out.LegacyAgentDefinitions = refs
		return nil
	}
	if receipt.NativeHome.IsZero() {
		return nil
	}
	if err := receipt.NativeHome.Validate(); err != nil {
		setLegacyInstructionError(out, "native legacy attribution: current native home is malformed")
		return nil
	}
	if receipt.ProviderSession == nil || receipt.ProviderSession.ProviderSessionID == "" {
		setLegacyInstructionError(out, "native legacy attribution: current native provider session is missing")
		return nil
	}

	rows, err := tx.Query(ctx, `SELECT h.generation, o.operation_id, o.config_revision,
		r.receipt_id, r.receipt_json
		FROM conversation_heads h
		JOIN operations o ON o.message_id = h.message_id AND o.conversation_id = h.conversation_id
		JOIN receipts r ON r.operation_id = o.operation_id
		WHERE h.conversation_id = ? AND h.generation <= ?
		  AND o.state = 'completed' AND r.outcome = 'completed'
		ORDER BY h.generation ASC`, conversationID, current.generation)
	if err != nil {
		return err
	}
	defer rows.Close()

	refs := make([]seam.NativeAgentDefinitionRef, 0)
	seenOperations := make(map[string]struct{})
	seenRefs := make(map[string]struct{})
	for rows.Next() {
		var generation, configRevision int64
		var operationID, receiptID, raw string
		if err := rows.Scan(&generation, &operationID, &configRevision, &receiptID, &raw); err != nil {
			return err
		}
		var historical seam.Receipt
		if err := json.Unmarshal([]byte(raw), &historical); err != nil {
			setLegacyInstructionError(out, "native legacy attribution: committed receipt is not valid JSON")
			return nil
		}
		if historical.NativeHome != receipt.NativeHome ||
			historical.ProviderSession == nil ||
			historical.ProviderSession.ProviderSessionID != receipt.ProviderSession.ProviderSessionID {
			continue
		}
		if _, exists := seenOperations[operationID]; exists {
			setLegacyInstructionError(out, "native legacy attribution: committed operation has ambiguous receipts")
			return nil
		}
		seenOperations[operationID] = struct{}{}
		if errText := validateCommittedReceipt(conversationID, current.standingAgent, operationID, configRevision, receiptID, historical); errText != "" {
			setLegacyInstructionError(out, errText)
			return nil
		}
		if historical.ProviderSession.StandingInstructions != nil {
			known, errText := validateNativeInstructionState(*historical.ProviderSession.StandingInstructions, current.standingAgent)
			if errText != "" {
				setLegacyInstructionError(out, errText)
				return nil
			}
			for _, ref := range known {
				key := fmt.Sprintf("%s\x00%d\x00%s", ref.Definition.StandingAgentID, ref.Definition.Revision, ref.Definition.Digest)
				if _, exists := seenRefs[key]; exists {
					continue
				}
				seenRefs[key] = struct{}{}
				refs = append(refs, ref)
				if len(refs) > seam.MaxLegacyAgentDefinitions {
					setLegacyInstructionError(out, "native legacy attribution: committed definition references exceed bound")
					return nil
				}
			}
			continue
		}

		if historical.AgentDefinition == nil {
			continue
		}
		definition := *historical.AgentDefinition
		ref := seam.NativeAgentDefinitionRef{
			Definition:     definition,
			ConfigRevision: seam.ConfigRevisionInt(configRevision),
		}
		if errText := validateNativeDefinitionRef(ref, current.standingAgent); errText != "" {
			setLegacyInstructionError(out, errText)
			return nil
		}
		key := fmt.Sprintf("%s\x00%d\x00%s", definition.StandingAgentID, definition.Revision, definition.Digest)
		if _, exists := seenRefs[key]; !exists {
			seenRefs[key] = struct{}{}
			refs = append(refs, ref)
			if len(refs) > seam.MaxLegacyAgentDefinitions {
				setLegacyInstructionError(out, "native legacy attribution: committed definition references exceed bound")
				return nil
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out.LegacyAgentDefinitions = refs
	return nil
}

func validateCommittedReceipt(conversationID, standingAgentID, operationID string, configRevision int64, receiptID string, receipt seam.Receipt) string {
	if configRevision <= 0 {
		return "native legacy attribution: committed config revision is invalid"
	}
	if receipt.Outcome != seam.OutcomeCompleted {
		return "native legacy attribution: receipt outcome is not completed"
	}
	if string(receipt.OperationID) != operationID || string(receipt.ReceiptID) != receiptID {
		return "native legacy attribution: receipt identity does not match its committed row"
	}
	if string(receipt.Causal.ConversationID) != conversationID {
		return "native legacy attribution: receipt conversation does not match its committed row"
	}
	if !receipt.ConfigRevision.IsZero() {
		expected, _ := json.Marshal(seam.ConfigRevisionInt(configRevision))
		actual, _ := json.Marshal(receipt.ConfigRevision)
		if !bytes.Equal(expected, actual) {
			return "native legacy attribution: receipt config revision does not match its committed row"
		}
	}
	if receipt.AgentDefinition != nil {
		if string(receipt.AgentDefinition.StandingAgentID) != standingAgentID {
			return "native legacy attribution: accepted definition belongs to another standing agent"
		}
		if receipt.AgentDefinition.Revision == 0 || receipt.AgentDefinition.Digest == "" || len(receipt.AgentDefinition.Digest) > 256 {
			return "native legacy attribution: accepted standing-agent evidence is incomplete"
		}
	}
	return ""
}

func validateNativeInstructionState(state seam.NativeStandingInstructionState, standingAgentID string) ([]seam.NativeAgentDefinitionRef, string) {
	if state.Format != seam.NativeStandingInstructionFormat {
		return nil, "native legacy attribution: unknown standing-instruction format"
	}
	if len(state.LegacyDefinitions) > seam.MaxLegacyAgentDefinitions {
		return nil, "native legacy attribution: standing-instruction references exceed bound"
	}
	refs := make([]seam.NativeAgentDefinitionRef, 0, len(state.LegacyDefinitions))
	seen := make(map[string]struct{}, len(state.LegacyDefinitions))
	for _, ref := range state.LegacyDefinitions {
		if errText := validateNativeDefinitionRef(ref, standingAgentID); errText != "" {
			return nil, errText
		}
		key := fmt.Sprintf("%s\x00%d\x00%s", ref.Definition.StandingAgentID, ref.Definition.Revision, ref.Definition.Digest)
		if _, exists := seen[key]; exists {
			return nil, "native legacy attribution: duplicate standing-instruction reference"
		}
		seen[key] = struct{}{}
		refs = append(refs, ref)
	}
	return refs, ""
}

func validateNativeDefinitionRef(ref seam.NativeAgentDefinitionRef, standingAgentID string) string {
	if string(ref.Definition.StandingAgentID) == "" || string(ref.Definition.StandingAgentID) != standingAgentID {
		return "native legacy attribution: standing-agent reference is invalid"
	}
	if ref.Definition.Revision == 0 || ref.Definition.Digest == "" {
		return "native legacy attribution: accepted standing-agent evidence is incomplete"
	}
	if len(ref.Definition.Digest) > 256 || ref.ConfigRevision.IsZero() || ref.ConfigRevision.String() == "" {
		return "native legacy attribution: standing-agent reference is unbounded or missing config revision"
	}
	return ""
}

func setLegacyInstructionError(out *seam.ContinuationSnapshot, message string) {
	if out.LegacyInstructionError == "" {
		out.LegacyInstructionError = message
	}
}
