package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// toolDelta is one streamed (or whole) tool-call fragment as the host sent it.
// Index is a pointer so a missing index is distinguishable from 0.
type toolDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type partialCall struct{ id, name, arguments string }

// toolAssembler joins tool-call fragments, repairing the shapes hosts get wrong.
// Each repair is counted by kind and logged at DEBUG when the call is finished.
type toolAssembler struct {
	calls   map[int]*partialCall
	last    int
	repairs map[string]int
}

func newToolAssembler() *toolAssembler {
	return &toolAssembler{calls: map[int]*partialCall{}, repairs: map[string]int{}}
}

func (t *toolAssembler) add(d toolDelta) {
	index := t.last
	switch {
	case d.Index != nil:
		index = *d.Index
	default:
		t.repairs["tool_call_missing_index"]++
		// A new name under a different id, with no index, starts the next call; otherwise it continues
		// the call in progress (index 0 for the first).
		if cur := t.calls[t.last]; cur != nil && cur.name != "" && d.Function.Name != "" && cur.id != d.ID {
			index = t.last + 1
		}
	}
	t.last = index
	call := t.calls[index]
	if call == nil {
		call = &partialCall{}
		t.calls[index] = call
	}
	if d.ID != "" {
		call.id = d.ID
	}
	call.name += d.Function.Name
	call.arguments += d.Function.Arguments
}

func (t *toolAssembler) count() int { return len(t.calls) }

// finish returns the completed calls in index order.
func (t *toolAssembler) finish(ctx context.Context, r *run) ([]seam.ToolCall, error) {
	indices := make([]int, 0, len(t.calls))
	for index := range t.calls {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	calls := make([]seam.ToolCall, 0, len(indices))
	for position, index := range indices {
		part := t.calls[index]
		if part.name == "" {
			r.l.WarnContext(ctx, "openaicompat invalid tool call", "index", index, "cause", "missing function name", "effect", "turn failed")
			return nil, errors.New("openaicompat: invalid streamed tool call")
		}
		if part.id == "" {
			t.repairs["tool_call_missing_id"]++ // ToolCallIdentity("") mints a host id
		}
		if part.arguments == "" {
			part.arguments = "{}"
			t.repairs["tool_call_empty_arguments"]++
		}
		if !openai.JSONObject([]byte(part.arguments)) {
			r.l.WarnContext(ctx, "openaicompat invalid tool call", "index", index, "cause", "arguments are not a JSON object", "argument_bytes", len(part.arguments), "effect", "turn failed")
			return nil, errors.New("openaicompat: invalid streamed tool call")
		}
		id, idSource := seam.ToolCallIdentity(part.id)
		calls = append(calls, seam.ToolCall{ID: id, IDSource: idSource, Name: part.name, Arguments: json.RawMessage(part.arguments), Index: position})
	}
	for kind, n := range t.repairs {
		r.repaired(ctx, kind, n)
	}
	return calls, nil
}

// repaired logs one kind of stream repair at DEBUG.
func (r *run) repaired(ctx context.Context, kind string, count int) {
	r.l.DebugContext(ctx, "openaicompat stream repair", "repair", kind, "count", count)
}
