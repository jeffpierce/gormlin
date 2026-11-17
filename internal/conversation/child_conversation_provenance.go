package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type committedRollovers struct {
	predecessors map[seam.OpaqueID]seam.ContextRollover
	successors   map[seam.OpaqueID]seam.ContextRollover
}

func readCommittedRollovers(ctx context.Context) (committedRollovers, error) {
	out := committedRollovers{predecessors: map[seam.OpaqueID]seam.ContextRollover{}, successors: map[seam.OpaqueID]seam.ContextRollover{}}
	commands, err := joinCommittedRolloverCommands(ctx)
	if err != nil {
		return committedRollovers{}, err
	}
	for _, command := range commands {
		record, readErr := readContextRollover(ctx, command)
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

func validateCommittedRollover(ctx context.Context, record seam.ContextRollover, agent seam.OpaqueID) error {
	if record.Phase != "committed" || record.Successor == nil || record.Predecessor.StandingAgentID != agent ||
		record.Successor.StandingAgentID != agent ||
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

// spawnedChildConversationIDs names the conversations that are spawned
// children: every recorded child origin and the context-rollover successors
// that follow from it. Parent metadata alone is not proof: user-created forks
// also carry parent coordinates. It only labels rows of the conversation
// list, so a rollover record that cannot be read ends that one chain where it
// is and is reported once; it never refuses the list.
func spawnedChildConversationIDs(ctx context.Context) (map[seam.OpaqueID]struct{}, error) {
	out := map[seam.OpaqueID]struct{}{}
	seeds := make([]seam.OpaqueID, 0)
	for _, rec := range allLoadedChildOrigins() {
		id := rec.Admission.Child.ConversationID
		out[id] = struct{}{}
		seeds = append(seeds, id)
	}
	if len(seeds) == 0 {
		return out, nil
	}
	rollovers, err := readCommittedRollovers(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		if _, seen := spawnedRolloverReported.LoadOrStore(err.Error(), true); !seen {
			slog.Default().Warn("conversation catalog: rollover records could not be read", "module", string(seam.ModuleConversation),
				"effect", "children are labelled from their own records; a child's later context is listed as a chat",
				"children", len(seeds), "error_type", fmt.Sprintf("%T", err), "cause", err.Error())
		}
		return out, nil
	}
	for _, current := range seeds {
		for {
			record, exists := rollovers.predecessors[current]
			if !exists || record.Successor == nil {
				break
			}
			current = record.Successor.ConversationID
			if _, seen := out[current]; seen {
				break
			}
			out[current] = struct{}{}
		}
	}
	return out, nil
}

// spawnedRolloverReported holds the rollover read failures already reported,
// one per distinct cause.
var spawnedRolloverReported sync.Map

// recordedConversationPredecessors walks committed rollover records back
// from the exact active conversation. The rollover records and matching bootstrap
// remain the sole authority for this view's compaction ancestry.
func recordedConversationPredecessors(ctx context.Context, active seam.OpaqueID) ([]seam.OpaqueID, error) {
	if active == "" {
		return nil, nil
	}
	agent, err := conversationStandingAgent(ctx, active)
	if err != nil {
		return nil, err
	}
	rollovers, err := readCommittedRollovers(ctx)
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
		if err = validateCommittedRollover(ctx, record, agent); err != nil {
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

func conversationStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, error) {
	return joinConversationStandingAgent(ctx, id)
}
