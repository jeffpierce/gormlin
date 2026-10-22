package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recoveryFrame struct {
	seq                  int64
	schema, key, payload string
}

func appendRecoveryFrameGuide(b *recoveryBuilder, frames []recoveryFrame) {
	if len(frames) == 0 {
		return
	}
	b.add(fmt.Sprintf("Saved frame coverage: %d rows for this attempt, conversation sequences %d-%d. Frame labels below are conversation-wide sequence numbers, not a list of every retained row. Accepted-envelope bookkeeping, reasoning and message lifecycle events, and paired provider proposals are deliberately not expanded.\n",
		len(frames), frames[0].seq, frames[len(frames)-1].seq))
	for i := 1; i < len(frames); i++ {
		previous, current := frames[i-1].seq, frames[i].seq
		if current > previous+1 {
			b.add(fmt.Sprintf("Conversation sequences %d-%d were not returned for this attempt; their contents are unknown in this projection and may belong to another operation.\n", previous+1, current-1))
		}
	}
}

type providerToolProposal struct {
	id        seam.OpaqueID
	name      string
	arguments json.RawMessage
}

// A provider tool_use start precedes host execution. Do not call it an
// executed tool, or treat this recognized shape as a corrupt host frame.
func readProviderToolProposal(e seam.StreamEvent) (providerToolProposal, bool) {
	call, ok := seam.ProviderToolProposal(e)
	if !ok {
		return providerToolProposal{}, false
	}
	return providerToolProposal{id: call.ID, name: call.Name, arguments: call.Arguments}, true
}

type recoveryHostStart struct {
	seq  int64
	name string
}

// Index only complete host execution starts in the same bounded frame slice.
// A proposal is collapsed only against a later start with exact call ID and
// tool name; an unmatched proposal remains visible with uncertain execution.
func recoveryHostStarts(frames []recoveryFrame) map[seam.OpaqueID][]recoveryHostStart {
	starts := make(map[seam.OpaqueID][]recoveryHostStart)
	for _, frame := range frames {
		if frame.schema != seam.SchemaStreamEvent || len(frame.payload) > maxRecoveryPayload {
			continue
		}
		var event seam.StreamEvent
		if json.Unmarshal([]byte(frame.payload), &event) != nil || event.EventType != seam.StreamToolStarted ||
			event.ToolEvent == nil || event.ToolEvent.ToolCallID == "" || event.ToolEvent.Name == "" {
			continue
		}
		id := event.ToolEvent.ToolCallID
		starts[id] = append(starts[id], recoveryHostStart{seq: frame.seq, name: event.ToolEvent.Name})
	}
	return starts
}

func proposalHostState(seq int64, proposal providerToolProposal, starts map[seam.OpaqueID][]recoveryHostStart) (matched, conflict bool) {
	for _, start := range starts[proposal.id] {
		if start.seq <= seq {
			continue
		}
		if start.name == proposal.name {
			return true, false
		}
		conflict = true
	}
	return false, conflict
}

func appendRecoveryStream(b *recoveryBuilder, seq int64, e seam.StreamEvent, started map[seam.OpaqueID]string, order *[]seam.OpaqueID, hostStarts map[seam.OpaqueID][]recoveryHostStart) {
	if e.ToolEvent != nil && e.ToolEvent.Status {
		return // a provider status card (retry, plan, notice), never a tool call
	}
	switch e.EventType {
	case seam.StreamContentDelta:
		if e.Delta == nil {
			b.add(fmt.Sprintf("Frame %d assistant text: unknown (missing delta).\n", seq))
			return
		}
		b.add(fmt.Sprintf("Frame %d assistant text: %s\n", seq, recoveryQuote(recoveryContent(*e.Delta))))
	case seam.StreamToolStarted:
		if e.ToolEvent == nil {
			proposal, ok := readProviderToolProposal(e)
			if !ok {
				b.add(fmt.Sprintf("Frame %d tool start: unknown (missing or malformed payload).\n", seq))
				return
			}
			matched, conflict := proposalHostState(seq, proposal, hostStarts)
			if matched {
				return
			}
			state := "matching host start unobserved in this recovery record"
			if conflict {
				state = "later host start reused this call ID with a different tool name; execution linkage unknown"
			}
			b.add(fmt.Sprintf("Frame %d provider requested tool: call=%s name=%s initial_arguments=%s; %s.\n",
				seq, recoveryQuote(string(proposal.id)), recoveryQuote(proposal.name), recoveryQuote(string(proposal.arguments)), state))
			return
		}
		t := e.ToolEvent
		if t.ToolCallID == "" || t.Name == "" {
			b.add(fmt.Sprintf("Frame %d tool start: unknown (missing call ID or name).\n", seq))
			return
		}
		b.add(fmt.Sprintf("Frame %d tool start: call=%s name=%s arguments=%s\n", seq, recoveryQuote(string(t.ToolCallID)), recoveryQuote(t.Name), recoveryQuote(string(t.Arguments))))
		started[t.ToolCallID] = t.Name
		*order = append(*order, t.ToolCallID)
	case seam.StreamToolProgress:
		if e.ToolEvent == nil {
			b.add(fmt.Sprintf("Frame %d tool progress: unknown (missing payload).\n", seq))
			return
		}
		b.add(fmt.Sprintf("Frame %d tool progress: call=%s note=%s\n", seq, recoveryQuote(string(e.ToolEvent.ToolCallID)), recoveryQuote(e.ToolEvent.Note)))
	case seam.StreamToolCompleted:
		if e.ToolEvent == nil {
			b.add(fmt.Sprintf("Frame %d tool completion: unknown (missing payload).\n", seq))
			return
		}
		t := e.ToolEvent
		if _, ok := started[t.ToolCallID]; !ok {
			b.add(fmt.Sprintf("Frame %d tool completion: start unknown; call=%s.\n", seq, recoveryQuote(string(t.ToolCallID))))
		}
		delete(started, t.ToolCallID)
		if t.Error != nil {
			b.add(fmt.Sprintf("Frame %d tool completion: call=%s error=%s\n", seq, recoveryQuote(string(t.ToolCallID)), recoveryQuote(t.Error.Message)))
		} else if t.Result != nil {
			b.add(fmt.Sprintf("Frame %d tool completion: call=%s is_error=%t result=%s\n", seq, recoveryQuote(string(t.ToolCallID)), t.Result.IsError, recoveryQuote(recoveryContent(t.Result.Content))))
		} else {
			b.add(fmt.Sprintf("Frame %d tool completion: call=%s outcome unknown (no result or error).\n", seq, recoveryQuote(string(t.ToolCallID))))
		}
	case seam.StreamMessageFailed, seam.StreamMessageCancelled:
		b.add(fmt.Sprintf("Frame %d stream terminal: %s\n", seq, e.EventType))
	}
}
