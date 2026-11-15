package actionlog

import (
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type action struct {
	StartSequence    int64  `json:"start_sequence"`
	OperationID      string `json:"operation_id"`
	CallID           string `json:"call_id"`
	Tool             string `json:"tool"`
	StartedAt        string `json:"started_at"`
	Observation      string `json:"observation"`
	TurnState        string `json:"turn_state"`
	ResultState      string `json:"result_state"`
	ArgumentsSummary string `json:"arguments_summary,omitempty"`
	ResultSummary    string `json:"result_summary,omitempty"`
}

type page struct {
	Coverage     string   `json:"coverage"`
	Actions      []action `json:"actions"`
	NextSequence *int64   `json:"next_before_sequence,omitempty"`
}

type detailEntry struct {
	action
	Arguments       any              `json:"arguments"`
	Result          []contentPreview `json:"result,omitempty"`
	ResultError     string           `json:"result_error,omitempty"`
	ResultTruncated bool             `json:"result_truncated"`
}

// starts returns the retained call starts of a conversation, newest first. A
// provider-requested start is superseded by the host's own start of the same
// call later in the same operation.
func starts(frames []frame) []frame {
	started := map[string]bool{}
	for _, f := range frames {
		if f.event.EventType == seam.StreamToolStarted && f.event.ToolEvent != nil && !f.event.ToolEvent.Status && f.event.ToolEvent.ToolCallID != "" {
			started[f.op+"\x00"+string(f.event.ToolEvent.ToolCallID)] = true
		}
	}
	var out []frame
	for _, f := range frames {
		if f.event.EventType != seam.StreamToolStarted {
			continue
		}
		if f.event.ToolEvent != nil && f.event.ToolEvent.Status {
			continue
		}
		if f.event.ToolEvent == nil {
			proposal, ok := seam.ProviderToolProposal(f.event)
			if !ok || started[f.op+"\x00"+string(proposal.ID)] {
				continue
			}
		}
		out = append(out, f)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].seq > out[b].seq })
	return out
}

func conversationFor(r *Recorder, operationID string) (string, error) {
	conversation, ok := r.conversationOf(operationID)
	if !ok {
		return "", fmt.Errorf("ERR-ACTION-LOG-UNAVAILABLE: accepted conversation is unavailable")
	}
	return conversation, nil
}

func list(r *Recorder, operationID string, req request) (page, error) {
	out := page{Coverage: "retained_tool_frames_only", Actions: []action{}}
	conversation, err := conversationFor(r, operationID)
	if err != nil {
		return out, err
	}
	frames, states := r.snapshot(conversation)
	var picked []frame
	for _, f := range starts(frames) {
		if req.BeforeSequence > 0 && f.seq >= req.BeforeSequence {
			continue
		}
		picked = append(picked, f)
	}
	hasMore := len(picked) > req.Limit
	if hasMore {
		picked = picked[:req.Limit]
	}
	for _, f := range picked {
		entry, _, _, err := project(frames, states, f)
		if err != nil {
			return out, err
		}
		out.Actions = append(out.Actions, entry)
	}
	if hasMore && len(out.Actions) > 0 {
		cursor := out.Actions[len(out.Actions)-1].StartSequence
		out.NextSequence = &cursor
	}
	return out, nil
}

func detail(r *Recorder, operationID string, sequence int64) (detailEntry, error) {
	var out detailEntry
	conversation, err := conversationFor(r, operationID)
	if err != nil {
		return out, err
	}
	frames, states := r.snapshot(conversation)
	var found *frame
	for _, f := range starts(frames) {
		if f.seq == sequence {
			f := f
			found = &f
			break
		}
	}
	if found == nil {
		return out, fmt.Errorf("ERR-ACTION-LOG-NOT-FOUND: start_sequence is not a retained call in this conversation")
	}
	entry, start, completed, err := project(frames, states, *found)
	if err != nil {
		return out, err
	}
	out.action = entry
	out.Arguments = redactedArguments(start.ToolEvent.Arguments, maxDetailBytes)
	if completed != nil && completed.ToolEvent != nil && completed.ToolEvent.Result != nil {
		out.Result, out.ResultTruncated = redactedContent(completed.ToolEvent.Result.Content, maxDetailBytes)
	} else if completed != nil && completed.ToolEvent != nil && completed.ToolEvent.Error != nil {
		out.ResultError = summarize(redactText(completed.ToolEvent.Error.Message), maxDetailBytes)
	}
	return out, nil
}

func project(frames []frame, states map[string]string, f frame) (action, seam.StreamEvent, *seam.StreamEvent, error) {
	state := states[f.op]
	if state == "" {
		state = "running"
	}
	entry := action{StartSequence: f.seq, OperationID: f.op, StartedAt: f.created.Format(time.RFC3339Nano),
		TurnState: state, ResultState: "no_completion_retained"}
	start := f.event
	entry.Observation = "tool_started"
	if start.ToolEvent == nil {
		entry.Observation = "provider_requested_only"
		if proposal, ok := seam.ProviderToolProposal(start); ok {
			start.ToolEvent = &seam.ToolStreamPayload{ToolCallID: proposal.ID,
				Name: proposal.Name, Arguments: proposal.Arguments}
		}
	}
	if start.ToolEvent == nil || start.ToolEvent.ToolCallID == "" {
		return entry, start, nil, fmt.Errorf("ERR-ACTION-LOG-CORRUPT: retained start has no call identity")
	}
	entry.CallID, entry.Tool = string(start.ToolEvent.ToolCallID), start.ToolEvent.Name
	entry.ArgumentsSummary = summarize(redactedArguments(start.ToolEvent.Arguments, 256), 160)
	complete := completion(frames, f.op, f.seq, entry.CallID)
	if complete != nil && complete.ToolEvent != nil {
		if result := complete.ToolEvent.Result; result != nil {
			if result.IsError {
				entry.ResultState = "error"
			} else {
				entry.ResultState = "completed"
			}
			entry.ResultSummary = summaryContent(result.Content)
		} else if complete.ToolEvent.Error != nil {
			entry.ResultState = "error"
			entry.ResultSummary = summarize(redactText(complete.ToolEvent.Error.Message), 160)
		}
	}
	return entry, start, complete, nil
}

// completion finds the first tool.completed of the call after its start.
func completion(frames []frame, operationID string, sequence int64, callID string) *seam.StreamEvent {
	for _, f := range frames {
		if f.op == operationID && f.seq > sequence && f.event.EventType == seam.StreamToolCompleted &&
			f.event.ToolEvent != nil && !f.event.ToolEvent.Status && string(f.event.ToolEvent.ToolCallID) == callID {
			event := f.event
			return &event
		}
	}
	return nil
}
