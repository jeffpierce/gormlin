package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rollover lookups over the context hub (context_hub.go): rollover intents
// and the bootstraps of committed successors live in this process. A lookup
// answers from the links the hub holds; a record that could not be read at
// start is not among them and was reported then.

// newestRolloverLocked returns the newest record match accepts. The hub holds
// one record per link after a rebuild; should two name the same link, the one
// added to hub.rolloverOrder last is the answer (order, not record times). The
// caller holds hub.mu.
func newestRolloverLocked(match func(seam.ContextRollover) bool) (*rolloverRecord, bool) {
	var best *rolloverRecord
	matches := 0
	for _, id := range hub.rolloverOrder {
		if record := hub.rollovers[id]; record != nil && match(record.view) {
			best = record
			matches++
		}
	}
	if matches > 1 {
		slog.Debug("rollover lookup matched several records; the last added is used", "module", "conversation",
			"matches", matches, "command_id", best.view.CommandID)
	}
	return best, best != nil
}

// rolloverWhere returns the newest rollover that match accepts.
func rolloverWhere(match func(seam.ContextRollover) bool) (seam.ContextRollover, bool) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if record, ok := newestRolloverLocked(match); ok {
		return record.view, true
	}
	return seam.ContextRollover{}, false
}

// committedRolloverInto returns the committed rollover that continued into
// successor: the link from its predecessor.
func committedRolloverInto(successor seam.OpaqueID) (seam.ContextRollover, bool) {
	return rolloverWhere(func(v seam.ContextRollover) bool {
		return v.Phase == "committed" && v.Successor != nil && v.Successor.ConversationID == successor
	})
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
// The error is always nil; the signature is kept for its callers.
func joinRolloverCommandFor(_ context.Context, predecessor seam.OpaqueID) (seam.OpaqueID, bool, error) {
	command, found := rolloverFromPredecessor(predecessor)
	return command, found, nil
}

// joinRolloverByPredecessor finds the rollover leaving a conversation. The
// error is always nil; the signature is kept for its callers.
func joinRolloverByPredecessor(_ context.Context, predecessor seam.OpaqueID) (seam.OpaqueID, bool, error) {
	command, found := rolloverFromPredecessor(predecessor)
	return command, found, nil
}

// joinRolloverCommandBySource finds the context rollover started from an
// operation. The error is always nil; the signature is kept for its callers.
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
