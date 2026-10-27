package conversation

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type catalogQueryReader interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

type committedRollovers struct {
	predecessors map[seam.OpaqueID]seam.ContextRollover
	successors   map[seam.OpaqueID]seam.ContextRollover
}

func readCommittedRolloversTx(ctx context.Context, q catalogQueryReader) (committedRollovers, error) {
	out := committedRollovers{predecessors: map[seam.OpaqueID]seam.ContextRollover{}, successors: map[seam.OpaqueID]seam.ContextRollover{}}
	commands, err := joinCommittedRolloverCommands(ctx)
	if err != nil {
		return committedRollovers{}, err
	}
	for _, command := range commands {
		record, readErr := readContextRolloverTx(ctx, q, command)
		if readErr != nil {
			return committedRollovers{}, readErr
		}
		if record.Successor == nil {
			return committedRollovers{}, admissionProtocol("conversation_rollover_successor_missing", "A committed rollover has no recorded successor.")
		}
		if _, exists := out.predecessors[record.Predecessor.ConversationID]; exists {
			return committedRollovers{}, admissionProtocol("conversation_rollover_predecessor_duplicate", "More than one committed rollover names the same predecessor.")
		}
		if _, exists := out.successors[record.Successor.ConversationID]; exists {
			return committedRollovers{}, admissionProtocol("conversation_rollover_successor_duplicate", "More than one committed rollover names the same successor.")
		}
		out.predecessors[record.Predecessor.ConversationID] = record
		out.successors[record.Successor.ConversationID] = record
	}
	return out, nil
}

func validateCommittedRolloverTx(ctx context.Context, _ catalogReader, record seam.ContextRollover, agent seam.OpaqueID) error {
	if record.Phase != "committed" || record.Successor == nil || record.Predecessor.StandingAgentID != agent ||
		record.Successor.StandingAgentID != agent || record.Writer.Principal != string(agent) ||
		record.SessionMemoryRef == "" || record.HandoffMemoryRef == "" || record.Bootstrap == "" {
		return admissionProtocol("conversation_rollover_provenance", "The committed rollover chain does not match its conversation.")
	}
	command, bootstrap, err := joinRolloverBootstrap(ctx, record.Successor.ConversationID)
	if err != nil {
		return err
	}
	if command != string(record.CommandID) || bootstrap != record.Bootstrap {
		return admissionProtocol("conversation_rollover_bootstrap_mismatch", "The committed rollover bootstrap does not match its successor.")
	}
	return nil
}

// spawnedChildConversationIDsTx follows only immutable child origins and their
// committed context-rollover successors. Parent metadata alone is not proof:
// user-created forks also carry parent coordinates.
func spawnedChildConversationIDsTx(ctx context.Context, q catalogQueryReader) (map[seam.OpaqueID]struct{}, error) {
	type seed struct{ conversation, agent string }
	seeds := make([]seed, 0)
	for _, rec := range allLoadedChildOrigins() {
		seeds = append(seeds, seed{string(rec.Admission.Child.ConversationID), string(rec.Admission.Child.StandingAgentID)})
	}
	out := make(map[seam.OpaqueID]struct{}, len(seeds))
	if len(seeds) == 0 {
		return out, nil
	}
	rollovers, err := readCommittedRolloversTx(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, item := range seeds {
		current, agent := seam.OpaqueID(item.conversation), seam.OpaqueID(item.agent)
		out[current] = struct{}{}
		for depth := 0; depth < 64; depth++ {
			record, exists := rollovers.predecessors[current]
			if !exists {
				break
			}
			if err = validateCommittedRolloverTx(ctx, q, record, agent); err != nil {
				return nil, err
			}
			current = record.Successor.ConversationID
			out[current] = struct{}{}
			if depth == 63 {
				return nil, admissionProtocol("conversation_child_rollover_depth", "The committed child rollover chain exceeds its traversal bound.")
			}
		}
	}
	return out, nil
}

// recordedConversationPredecessorsTx walks committed rollover records back
// from the exact active conversation. The rollover table and matching bootstrap
// remain the sole authority for this view's compaction ancestry.
func recordedConversationPredecessorsTx(ctx context.Context, q catalogQueryReader, active seam.OpaqueID) ([]seam.OpaqueID, error) {
	if active == "" {
		return nil, nil
	}
	agent, err := conversationStandingAgentTx(ctx, q, active)
	if err != nil {
		return nil, err
	}
	rollovers, err := readCommittedRolloversTx(ctx, q)
	if err != nil {
		return nil, err
	}
	seen := map[seam.OpaqueID]bool{active: true}
	chain := []seam.OpaqueID{active}
	current := active
	for depth := 0; depth < 64; depth++ {
		record, exists := rollovers.successors[current]
		if !exists {
			return chain, nil
		}
		if err = validateCommittedRolloverTx(ctx, q, record, agent); err != nil {
			return nil, err
		}
		current = record.Predecessor.ConversationID
		if seen[current] {
			return nil, admissionProtocol("conversation_parent_rollover_cycle", "The committed rollover chain contains a cycle.")
		}
		seen[current] = true
		chain = append(chain, current)
		if depth == 63 {
			return nil, admissionProtocol("conversation_parent_rollover_depth", "The committed rollover chain exceeds its traversal bound.")
		}
	}
	return chain, nil
}

func conversationStandingAgentTx(ctx context.Context, _ catalogReader, id seam.OpaqueID) (seam.OpaqueID, error) {
	return joinConversationStandingAgent(ctx, id)
}
