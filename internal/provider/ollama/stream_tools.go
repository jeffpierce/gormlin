package ollama

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// emitContent publishes assistant text. Under the text tool protocol it first
// separates tagged calls (text_tools.go) so the transcript shows the call as a
// tool call, not as raw markup.
func (d *decoder) emitContent(text string) error {
	if d.textTools == nil {
		c := seam.TextContent(text)
		return d.emit(seam.StreamContentDelta, &c, nil)
	}
	return d.emitTextToolOutput(d.textTools.push(text))
}

func (d *decoder) finishTextTools() error {
	if d.textTools == nil {
		return nil
	}
	return d.emitTextToolOutput(d.textTools.finish())
}

func (d *decoder) emitTextToolOutput(parts []textToolPart) error {
	for _, part := range parts {
		if !part.call {
			if part.text != "" {
				c := seam.TextContent(part.text)
				if err := d.emit(seam.StreamContentDelta, &c, nil); err != nil {
					return err
				}
			}
			continue
		}
		body := part.text
		name, args, ok := parseTextToolCall(body)
		if ok && !d.textTools.names[name] {
			// A call naming a tool that was not offered is shown, not run.
			d.textTools.unknown++
			ok = false
		} else if !ok {
			d.textTools.malformed++
		}
		if !ok {
			// Shown as written: the model tried a call Gormlin cannot read,
			// and the operator should see that rather than a silent gap.
			c := seam.TextContent(textToolOpen + body + textToolClose)
			if err := d.emit(seam.StreamContentDelta, &c, nil); err != nil {
				return err
			}
			continue
		}
		d.textTools.calls++
		if err := d.addToolCall("", name, args, nil); err != nil {
			return err
		}
	}
	return nil
}

// noteTextTools records what the text tool protocol produced for one answer.
// An unreadable call, a call naming a tool that was not offered, and
// call-shaped JSON followed by prose are shown as text and were not run; a
// tool result the model wrote itself is not shown.
func noteTextTools(u *diag.Unit, f *textToolFilter) {
	if f == nil {
		return
	}
	note(u, "text_tools", "parsed", f.calls, "unreadable", f.malformed, "unknown_tool", f.unknown,
		"call_shaped_with_prose", f.prose, "invented_results_dropped", f.fabricated)
}

func (d *decoder) nativeToolCall(wire wireCall) error {
	if wire.Type != "" && wire.Type != "function" {
		return responseFail("unsupported_tool_call_type")
	}
	if wire.Function.Index != nil && *wire.Function.Index < 0 {
		return responseFail("invalid_tool_call_index")
	}
	if wire.Function.Name == "" || len(wire.Function.Name) > 1024 || strings.IndexFunc(wire.Function.Name, unicode.IsControl) >= 0 || !jsonObject(wire.Function.Arguments) || len(wire.ID) > 1024 || strings.IndexFunc(wire.ID, unicode.IsControl) >= 0 {
		return responseFail("invalid_tool_call_response")
	}
	return d.addToolCall(wire.ID, wire.Function.Name, wire.Function.Arguments, wire.Function.Index)
}

func (d *decoder) addToolCall(providerID, name string, arguments json.RawMessage, index *int) error {
	if len(d.out.ToolCalls) >= seam.ProviderModelLimit {
		return responseFail("tool_call_limit_exceeded")
	}
	id, source := seam.ToolCallIdentity(providerID)
	if d.ids[id] {
		return responseFail("duplicate_provider_tool_id")
	}
	d.ids[id] = true
	call := seam.ToolCall{ID: id, IDSource: source, Name: name, Arguments: append(json.RawMessage(nil), arguments...), Index: len(d.out.ToolCalls)}
	if index != nil {
		call.Index = *index
	}
	d.out.ToolCalls = append(d.out.ToolCalls, call)
	c := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}
	var item *string
	if source == seam.ToolCallIDProvider {
		value := string(id)
		item = &value
	}
	return d.emit(seam.StreamToolStarted, &c, item)
}
