package ollama

import (
	"encoding/json"
	"log/slog"
	"strings"
	"unicode"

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
	visible, bodies := d.textTools.push(text)
	return d.emitTextToolOutput(visible, bodies)
}

func (d *decoder) finishTextTools() error {
	if d.textTools == nil {
		return nil
	}
	visible, bodies := d.textTools.finish()
	return d.emitTextToolOutput(visible, bodies)
}

func (d *decoder) emitTextToolOutput(visible string, bodies []string) error {
	if visible != "" {
		c := seam.TextContent(visible)
		if err := d.emit(seam.StreamContentDelta, &c, nil); err != nil {
			return err
		}
	}
	for _, body := range bodies {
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

// logTextTools records what the text tool protocol produced for one answer.
// A malformed call is a WARN: the model tried to act and Gormlin could not
// read the call, so it was shown as text instead of run.
func logTextTools(log *slog.Logger, f *textToolFilter) {
	if f == nil {
		return
	}
	if f.malformed > 0 || f.fabricated > 0 || f.prose > 0 || f.unknown > 0 {
		log.Warn("ollama text tool calls unreadable or invented", "tools_delivery", "text_protocol", "tool_calls_parsed", f.calls,
			"tool_calls_unreadable", f.malformed, "tool_calls_unknown_tool", f.unknown,
			"call_shaped_answers_with_prose", f.prose, "invented_tool_results_dropped", f.fabricated,
			"consequence", "an unreadable call, a call naming a tool that was not offered, and call-shaped JSON followed by prose "+
				"are shown as text and were not run; a tool result the model wrote itself is not shown")
		return
	}
	log.Info("ollama text tool calls parsed", "tools_delivery", "text_protocol", "tool_calls_parsed", f.calls)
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
