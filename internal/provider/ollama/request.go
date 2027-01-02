package ollama

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type wireFunction struct {
	Index     *int            `json:"index,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}
type wireCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function wireFunction `json:"function"`
}
type wireMessage struct {
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	Thinking   string            `json:"thinking,omitempty"`
	ToolCalls  []wireCall        `json:"tool_calls,omitempty"`
	ToolName   string            `json:"tool_name,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	Images     []json.RawMessage `json:"images,omitempty"`
}
type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}
type wireRequest struct {
	Model    string         `json:"model"`
	Messages []wireMessage  `json:"messages"`
	Tools    []wireTool     `json:"tools,omitempty"`
	Options  map[string]any `json:"options,omitempty"`
	Think    any            `json:"think,omitempty"`
	Stream   bool           `json:"stream"`
	Truncate bool           `json:"truncate"` // always false: never drop turns unseen (context_overflow.go)
	Shift    bool           `json:"shift"`    // always false: never slide history out mid-reply
}
type requestBuilder struct {
	messages           []wireMessage
	calls              map[seam.OpaqueID]seam.ToolCall
	supportsImageInput bool
	toolResultImages   bool // tool-result images go as media only to a reported vision model
	replayStripped     int
	foreign            foreignReasoning
	// textTools replays tool calls and results in the text protocol
	// (text_tools.go) for a model that does not advertise native tools.
	textTools bool
	generated generatedImages // earlier generated images held for a user message
}

// encodeWithPlan reports the foreign reasoning it omitted through reasoning
// (nil when the caller does not log the dispatch).
func (a *Adapter) encodeWithPlan(req seam.DispatchRequest, observe bool, plan *requestPlan, reasoning *foreignReasoning) ([]byte, *requestObservation, error) {
	definitions, err := a.toolDefinitions(req)
	if err != nil {
		return nil, nil, err
	}
	native, text := plan.tools.apply(definitions)
	// A model without native tools keeps replaying earlier calls as text even
	// on a turn whose tools were withheld (tools_window.go).
	replayText := len(text) > 0 || (plan.tools.withheld && plan.tools.decision == toolsNotAdvertised)
	b := requestBuilder{calls: make(map[seam.OpaqueID]seam.ToolCall), supportsImageInput: a.SupportsImageInputFor(req), textTools: replayText,
		toolResultImages: a.DeliversToolResultImagesFor(req), generated: generatedImages{route: req.RouteModel}}
	hostContextInstructions := provider.HostContextInstructions(req)
	standing, selection := provider.StandingInstructionsForWindow(req, plan.standingWindow(req))
	plan.standing = selection
	if standing != "" {
		b.messages = append(b.messages, wireMessage{Role: "system", Content: standing})
	}
	if hostContextInstructions != "" {
		b.messages = append(b.messages, wireMessage{Role: "system", Content: hostContextInstructions})
	}
	if len(text) > 0 {
		instructions, err := textToolInstructions(text)
		if err != nil {
			return nil, nil, err
		}
		b.messages = append(b.messages, wireMessage{Role: "system", Content: instructions})
	}
	if req.History.Recovery != nil && req.History.Recovery.Text != "" {
		b.messages = append(b.messages, wireMessage{Role: "system", Content: req.History.Recovery.Text})
	}
	for _, entry := range req.History.Entries {
		if entry.WorkingTurns != nil {
			if err := b.working(*entry.WorkingTurns); err != nil {
				return nil, nil, err
			}
		} else {
			if err := b.turn("user", entry.Input); err != nil {
				return nil, nil, err
			}
			if entry.Response != nil {
				if err := b.turn("assistant", *entry.Response); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	var currentPrompt seam.Content
	var currentPromptSource string
	if req.WorkingTurns != nil {
		currentTurns := req.CurrentPromptWorkingTurns()
		if observe {
			currentPrompt, currentPromptSource = firstUserPrompt(currentTurns)
		}
		if err := b.working(*currentTurns); err != nil {
			return nil, nil, err
		}
	} else {
		currentPrompt = req.CurrentPromptInput()
		currentPromptSource = "current_prompt_input"
		if err := b.turn("user", currentPrompt); err != nil {
			return nil, nil, err
		}
	}
	b.finishGeneratedImages()
	body := wireRequest{Model: req.Binding.VendorModelID, Messages: b.messages, Stream: req.Command.Stream}
	if req.Purpose == "context_compaction" {
		body.Think = false
	} else {
		body.Think = ollamaThinkRequest(req.ReasoningEffort, req.RouteModel)
	}
	body.Options = plan.options(req)
	body.Tools = wireTools(native)
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil, fail("request_encoding_failed")
	}
	if len(raw) > requestLimit {
		return nil, nil, fail("request_size_exceeded")
	}
	var observation *requestObservation
	if observe {
		observation = observePreparedRequest(body.Messages, raw, req.Command.Input, currentPrompt, currentPromptSource, hostContextInstructions, req.Purpose)
		observation.observeTools(body.Tools, b.replayStripped)
	}
	if reasoning != nil {
		*reasoning = b.foreign
		a.logGeneratedImages(req, b.generated)
	}
	return raw, observation, nil
}

func (b *requestBuilder) working(sequence seam.WorkingTurnSequence) error {
	for _, t := range sequence.Turns {
		if err := b.turn(string(t.Role), t.Content); err != nil {
			return err
		}
	}
	return nil
}

func (b *requestBuilder) turn(role string, content seam.Content) error {
	if role != "assistant" && role != "user" {
		return fail("unsupported_turn_role")
	}
	current := wireMessage{Role: role}
	flush := func() {
		if current.Thinking != "" {
			var o, c int
			current.Thinking, o, c = stripReplayMarkers(current.Thinking)
			b.replayStripped += o + c
		}
		if current.Content != "" || current.Thinking != "" || len(current.ToolCalls) > 0 || len(current.Images) > 0 {
			b.messages = append(b.messages, current)
		}
		current = wireMessage{Role: role}
	}
	for _, block := range content.Blocks {
		// ProviderPart is opaque state for another provider's wire. Ollama
		// imports the neutral text/tool shape and deliberately omits it;
		// structured foreign reasoning is omitted whole (request_reasoning.go).
		switch block.Type {
		case seam.ContentBlockText:
			if block.ToolCall != nil || block.ToolResult != nil || hasMediaMetadata(block) {
				return fail("invalid_text_block")
			}
			text, err := canonicalText(block)
			if err != nil {
				return err
			}
			current.Content += text
		case seam.ContentBlockReasoning:
			if err := b.reasoning(role, block, &current); err != nil {
				return err
			}
		case seam.ContentBlockToolUse:
			call := block.ToolCall
			if role != "assistant" || call == nil || block.ToolResult != nil || hasMediaMetadata(block) || call.ID == "" || call.Name == "" || !jsonObject(call.Arguments) {
				return fail("invalid_tool_call_history")
			}
			if err := validateCallMirror(block); err != nil {
				return err
			}
			if _, exists := b.calls[call.ID]; exists {
				return fail("duplicate_tool_call_history")
			}
			if call.IDSource != "" && call.IDSource != seam.ToolCallIDProvider && call.IDSource != seam.ToolCallIDHost {
				return fail("unknown_tool_identity_source")
			}
			b.calls[call.ID] = *call
			if b.textTools {
				current.Content += textToolCall(*call)
				continue
			}
			index := call.Index
			wc := wireCall{Function: wireFunction{Index: &index, Name: call.Name, Arguments: call.Arguments}}
			if call.IDSource != seam.ToolCallIDHost {
				wc.ID = string(call.ID)
			}
			current.ToolCalls = append(current.ToolCalls, wc)
		case seam.ContentBlockImage:
			if err := b.imageBlock(role, block, &current); err != nil {
				return err
			}
		case seam.ContentBlockToolResult:
			result := block.ToolResult
			if result == nil || block.ToolCall != nil {
				return fail("invalid_tool_result_history")
			}
			if err := validateResultMirror(block); err != nil {
				return err
			}
			call, ok := b.calls[result.ToolCallID]
			if !ok {
				return fail("tool_result_call_not_found")
			}
			b.generated.results++
			text, images, err := b.toolResultContent(*result)
			if err != nil {
				return err
			}
			// Ollama has no is_error field. Preserve that semantic in structured text.
			if result.IsError {
				raw, _ := json.Marshal(struct {
					IsError bool   `json:"is_error"`
					Content string `json:"content"`
				}{true, text})
				text = string(raw)
			}
			flush()
			if b.textTools {
				b.messages = append(b.messages, wireMessage{Role: "user", Content: textToolResult(call.Name, text), Images: images})
				continue
			}
			m := wireMessage{Role: "tool", ToolName: call.Name, Content: text, Images: images}
			if call.IDSource != seam.ToolCallIDHost {
				m.ToolCallID = string(call.ID)
			}
			b.messages = append(b.messages, m)
		default:
			return fail("unsupported_content_kind")
		}
	}
	flush()
	b.flushGeneratedImages()
	return nil
}

func jsonObject(raw []byte) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}
