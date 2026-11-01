package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rollover lookups over the context hub (context_hub.go): rollover intents
// and the bootstraps of committed successors live in this process.

// rolloverWhere returns the oldest rollover that match accepts.
func rolloverWhere(match func(seam.ContextRollover) bool) (seam.ContextRollover, bool) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, id := range hub.rolloverOrder {
		if record := hub.rollovers[id]; record != nil && match(record.view) {
			return record.view, true
		}
	}
	return seam.ContextRollover{}, false
}

// joinCommittedRolloverCommands: command ids of committed context rollovers, oldest first.
func joinCommittedRolloverCommands(context.Context) ([]seam.OpaqueID, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	var out []seam.OpaqueID
	for _, id := range hub.rolloverOrder {
		if record := hub.rollovers[id]; record != nil && record.view.Phase == "committed" {
			out = append(out, id)
		}
	}
	return out, nil
}

// joinRolloverBootstrap: command id and content of the bootstrap that seeded a
// rollover successor.
func joinRolloverBootstrap(_ context.Context, successor seam.OpaqueID) (string, string, error) {
	hub.mu.Lock()
	boot, ok := hub.bootstraps[successor]
	hub.mu.Unlock()
	if !ok {
		slog.Default().Info("conversation: rollover successor has no bootstrap", "module", string(seam.ModuleConversation),
			"successor_conversation_id", successor)
		return "", "", admissionProtocol("conversation_rollover_bootstrap_missing", "The rollover successor has no recorded bootstrap.")
	}
	return string(boot.command), boot.content, nil
}

func rolloverFromPredecessor(predecessor seam.OpaqueID) (seam.OpaqueID, bool) {
	view, found := rolloverWhere(func(v seam.ContextRollover) bool { return v.Predecessor.ConversationID == predecessor })
	return view.CommandID, found
}

func rolloverFromSource(operation seam.OpaqueID) (seam.ContextRollover, bool) {
	if operation == "" {
		return seam.ContextRollover{}, false
	}
	return rolloverWhere(func(v seam.ContextRollover) bool { return v.SourceOperationID == operation })
}

// joinRolloverCommandFor: the rollover whose predecessor is this conversation.
func joinRolloverCommandFor(_ context.Context, predecessor seam.OpaqueID) (seam.OpaqueID, bool, error) {
	command, found := rolloverFromPredecessor(predecessor)
	return command, found, nil
}

// joinRolloverByPredecessor finds the rollover leaving a conversation.
func joinRolloverByPredecessor(_ context.Context, predecessor seam.OpaqueID) (seam.OpaqueID, bool, error) {
	command, found := rolloverFromPredecessor(predecessor)
	return command, found, nil
}

// joinRolloverCommandBySource finds the context rollover started from an operation.
func joinRolloverCommandBySource(_ context.Context, operation seam.OpaqueID) (seam.OpaqueID, bool, error) {
	view, found := rolloverFromSource(operation)
	return view.CommandID, found, nil
}

// joinRolloverForSourceOperation: the rollover started from this operation,
// with its committed successor coordinate as JSON.
func joinRolloverForSourceOperation(_ context.Context, operation seam.OpaqueID) (command, phase, successorJSON string, found bool, err error) {
	view, found := rolloverFromSource(operation)
	if !found {
		return "", "", "", false, nil
	}
	if view.Successor != nil {
		raw, marshalErr := json.Marshal(*view.Successor)
		if marshalErr != nil {
			return "", "", "", false, fmt.Errorf("conversation: encode rollover %s successor: %w", view.CommandID, marshalErr)
		}
		successorJSON = string(raw)
	}
	return string(view.CommandID), view.Phase, successorJSON, true, nil
}
