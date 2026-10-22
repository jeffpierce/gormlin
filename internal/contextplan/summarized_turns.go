package contextplan

import "github.com/jeffpierce/gormlin/internal/seam"

func summarizedEntry(e seam.TranscriptEntry) seam.ContextSummarizedTurn {
	ref := seam.ContextSummarizedTurn{Kind: "committed_entry", ConversationGeneration: e.ConversationGeneration,
		MessageID: e.MessageID, OperationID: e.OperationID}
	for _, item := range e.InboxItems {
		ref.InboxItemIDs = appendID(ref.InboxItemIDs, item.ItemID)
	}
	if e.WorkingTurns != nil {
		for _, turn := range e.WorkingTurns.Turns {
			ref.WorkingSequences = append(ref.WorkingSequences, turn.Sequence)
			addWorkingReferences(&ref, turn)
		}
	} else {
		addContentToolIDs(&ref, e.Input)
		if e.Response != nil {
			addContentToolIDs(&ref, *e.Response)
		}
	}
	return ref
}

func summarizedWorkingTurns(operation seam.OpaqueID, turns []seam.WorkingTurn) seam.ContextSummarizedTurn {
	ref := seam.ContextSummarizedTurn{Kind: "working_turns", OperationID: operation}
	for _, turn := range turns {
		ref.WorkingSequences = append(ref.WorkingSequences, turn.Sequence)
		addWorkingReferences(&ref, turn)
	}
	return ref
}

func addWorkingReferences(ref *seam.ContextSummarizedTurn, turn seam.WorkingTurn) {
	for _, link := range turn.ControlLinks {
		ref.InboxItemIDs = appendID(ref.InboxItemIDs, link.InboxItemID)
	}
	addContentToolIDs(ref, turn.Content)
}

func addContentToolIDs(ref *seam.ContextSummarizedTurn, content seam.Content) {
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockToolUse && block.ToolCall != nil {
			ref.ToolCallIDs = appendID(ref.ToolCallIDs, block.ToolCall.ID)
		}
		if block.Type == seam.ContentBlockToolResult && block.ToolResult != nil {
			ref.ToolCallIDs = appendID(ref.ToolCallIDs, block.ToolResult.ToolCallID)
		}
	}
}

func appendID(ids []seam.OpaqueID, id seam.OpaqueID) []seam.OpaqueID {
	if id == "" {
		return ids
	}
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	return append(ids, id)
}
