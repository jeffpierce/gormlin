package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
)

// References are shell-owned conversation bookkeeping. They do not send input
// to the native page and must remain usable while an agent owns that page.
// The outer handler still checks the current browser target and generation;
// this handler binds metadata edits to the exact authenticated shell endpoint.
func (b *browserWiring) controlAnswerReference(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	e := b.ownerEndpoint
	if e.EndpointID == "" || cmd.Endpoint.EndpointID != e.EndpointID || cmd.Endpoint.Generation != e.Generation ||
		cmd.Endpoint.PrincipalID != e.PrincipalID || cmd.Endpoint.HostID != e.HostID {
		result.Outcome, result.ErrorCode = "rejected", "answer_endpoint_mismatch"
		return result
	}
	var err error
	if cmd.Action == bridge.BrowserActionRecordAnswer {
		err = b.recordAnswerReference(ctx, cmd)
	} else {
		err = b.closeAnswerReference(cmd.AnswerID)
	}
	if err == nil {
		err = b.persistAnswerChange()
	}
	if err != nil {
		result.Outcome, result.ErrorCode, result.Error = "rejected", "answer_reference_failed", err.Error()
		b.log.Warn("browser answer reference failed", "module", "browser", "action", cmd.Action,
			"answer_id", cmd.AnswerID, "operation_id", cmd.OperationID, "error", err.Error())
		return result
	}
	result.Outcome = "accepted"
	result.InputOwner = b.ownerSnapshot()
	b.mu.Lock()
	b.populateLibraryLocked(&result)
	b.mu.Unlock()
	b.log.Info("browser answer reference saved", "module", "browser", "receipt", true, "action", cmd.Action,
		"answer_id", cmd.AnswerID, "conversation_id", cmd.ConversationID, "operation_id", cmd.OperationID)
	return result
}
