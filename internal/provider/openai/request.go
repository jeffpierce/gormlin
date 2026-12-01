package openai

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type wireCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}
type wireMessage struct {
	Role           string            `json:"role"`
	Content        string            `json:"content,omitempty"`
	ToolCalls      []wireCall        `json:"tool_calls,omitempty"`
	ToolCallID     string            `json:"tool_call_id,omitempty"`
	ResponsesItems []json.RawMessage `json:"responses_items,omitempty"`
	Parts          []wirePart        `json:"parts,omitempty"`
	toolImages     []chatToolImage   // Chat Completions only: sent in the user message after the tool messages
}
type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type requestBuilder struct {
	messages  []wireMessage
	calls     map[seam.OpaqueID]seam.ToolCall
	answered  map[seam.OpaqueID]bool
	responses bool
	binding   seam.BindingCoordinate
	replay    reasoningReplay
	// imageReplay: the hosted image tool is offered, so an image this account
	// generated replays as an input_image (pendingImages: request_generated_images.go).
	imageReplay   bool
	pendingImages []wireMessage
}

// encodeRequest also reports which saved reasoning parts it replayed or left
// out; the adapter logs omissions once the request is ready to send.
func encodeRequest(req seam.DispatchRequest, definitions func() []seam.ToolDefinition) ([]byte, reasoningReplay, error) {
	return encodeRequestWith(req, definitions, ChatRequestOptions{})
}

func encodeRequestWith(req seam.DispatchRequest, definitions func() []seam.ToolDefinition, opts ChatRequestOptions) ([]byte, reasoningReplay, error) {
	responsesModel := usesResponsesAPI(req.Binding.VendorModelID) && !opts.Compat
	if req.Purpose == "context_compaction" &&
		(responsesModel || hasOpenAIReasoningEffort(req)) {
		req.ReasoningEffort = lowestOpenAIReasoningEffort(req)
	}
	if err := validateParameters(req); err != nil {
		return nil, reasoningReplay{}, err
	}
	b := requestBuilder{calls: make(map[seam.OpaqueID]seam.ToolCall), answered: make(map[seam.OpaqueID]bool),
		responses: responsesModel, binding: req.Binding, imageReplay: !opts.Compat && imageGenerationOffer(req).offered}
	if req.AgentDefinition != nil {
		b.messages = append(b.messages, wireMessage{Role: "system", Content: provider.ComposeStandingAgentInstructions(req.AgentDefinition.EffectiveInstructions())})
	}
	if host := provider.HostContextInstructions(req); host != "" {
		b.messages = append(b.messages, wireMessage{Role: "system", Content: host})
	}
	if req.History.Recovery != nil && req.History.Recovery.Text != "" {
		b.messages = append(b.messages, wireMessage{Role: "system", Content: req.History.Recovery.Text})
	}
	for _, entry := range req.History.Entries {
		if entry.WorkingTurns != nil {
			if err := b.working(*entry.WorkingTurns); err != nil {
				return nil, reasoningReplay{}, err
			}
		} else {
			if err := b.turn("user", entry.Input); err != nil {
				return nil, reasoningReplay{}, err
			}
			if entry.Response != nil {
				if err := b.turn("assistant", *entry.Response); err != nil {
					return nil, reasoningReplay{}, err
				}
			}
		}
	}
	if req.WorkingTurns != nil {
		if err := b.working(*req.CurrentPromptWorkingTurns()); err != nil {
			return nil, reasoningReplay{}, err
		}
	} else if err := b.turn("user", req.CurrentPromptInput()); err != nil {
		return nil, reasoningReplay{}, err
	}
	if err := b.requireAllCallsAnswered(); err != nil {
		return nil, reasoningReplay{}, err
	}
	var wireMessages any = b.messages
	if !b.responses {
		wireMessages = b.chatWireMessages()
	}
	body := map[string]any{"model": req.Binding.VendorModelID, "messages": wireMessages, "stream": req.Command.Stream}
	if req.MaxTokens > 0 {
		body[opts.tokenLimitParam()] = req.MaxTokens
	}
	if req.Temperature != nil && (opts.Compat || temperatureAccepted(req.ReasoningEffort)) {
		body["temperature"] = *req.Temperature
	}
	if req.ReasoningEffort != "" {
		body["reasoning_effort"] = req.ReasoningEffort
	}
	if req.Command.Stream && !opts.OmitStreamUsage {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	var defs []seam.ToolDefinition
	var bodyTools []wireTool
	if req.Purpose == "context_compaction" {
		defs = nil
	} else if req.HostTools != nil {
		advertised, _ := req.HostTools.Advertised(false)
		defs = append(defs, advertised...)
	} else if definitions != nil {
		defs = append(defs, definitions()...)
	}
	sort.SliceStable(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	for _, d := range defs {
		if d.Name == "" || !jsonObject(d.InputSchema) {
			return nil, reasoningReplay{}, refuse("invalid_tool_definition")
		}
		t := wireTool{Type: "function"}
		t.Function.Name, t.Function.Description, t.Function.Parameters = d.Name, d.Description, d.InputSchema
		bodyTools = append(bodyTools, t)
	}
	if len(bodyTools) > 0 {
		body["tools"] = bodyTools
	}
	for key, value := range opts.Extra {
		body[key] = value
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, reasoningReplay{}, err
	}
	if len(raw) > 32<<20 {
		return nil, reasoningReplay{}, refuse("request_size_exceeded")
	}
	return raw, b.replay, nil
}

func hasOpenAIReasoningEffort(req seam.DispatchRequest) bool {
	return req.RouteModel != nil && req.RouteModel.Capabilities != nil &&
		req.RouteModel.Capabilities.Effort != nil &&
		len(req.RouteModel.Capabilities.Effort.Levels) > 0
}

func lowestOpenAIReasoningEffort(req seam.DispatchRequest) string {
	if req.RouteModel != nil && req.RouteModel.Capabilities != nil && req.RouteModel.Capabilities.Effort != nil {
		levels := req.RouteModel.Capabilities.Effort.Levels
		for _, level := range []string{"none", "minimal", "low", "medium", "high", "xhigh"} {
			if _, ok := levels[level]; ok {
				return level
			}
		}
	}
	return "low"
}

// UnsupportedSelectionError is returned only for a malformed local parameter.
// Model-specific support is established by the selected provider response.
type UnsupportedSelectionError struct{ Parameter, Model, Reason string }

func (e *UnsupportedSelectionError) Error() string {
	return fmt.Sprintf("openai: %s unsupported for %s (%s)", e.Parameter, e.Model, e.Reason)
}

// temperatureAccepted is OpenAI's rule for both endpoints: sampling temperature
// is rejected in reasoning mode, i.e. whenever reasoning effort is not none.
func temperatureAccepted(effort string) bool { return effort == "" || effort == "none" }

func validateParameters(req seam.DispatchRequest) error {
	model := req.Binding.VendorModelID
	if req.ReasoningEffort != "" && !seam.ValidReasoningEffort(req.ReasoningEffort) {
		return &UnsupportedSelectionError{Parameter: "reasoning_effort", Model: model, Reason: "must be a valid native effort token"}
	}
	if req.Temperature != nil && (math.IsNaN(*req.Temperature) || math.IsInf(*req.Temperature, 0) || *req.Temperature < 0 || *req.Temperature > 2) {
		return &UnsupportedSelectionError{Parameter: "temperature", Model: model, Reason: "must be a finite number from 0 to 2"}
	}
	return nil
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
	if role != "user" && role != "assistant" {
		return refuse("unsupported_turn_role")
	}
	current := wireMessage{Role: role}
	flush := func() {
		if !hasImagePart(current.Parts) {
			current.Parts = nil
		}
		if current.Content != "" || len(current.ToolCalls) > 0 || len(current.Parts) > 0 {
			b.messages = append(b.messages, current)
		}
		current = wireMessage{Role: role}
	}
	for _, block := range content.Blocks {
		switch block.Type {
		case seam.ContentBlockText, seam.ContentBlockReasoning:
			if block.ToolCall != nil || block.ToolResult != nil {
				return refuse("invalid_text_block")
			}
			if block.Type == seam.ContentBlockReasoning {
				// Reasoning always closes the visible message before it, replayed
				// or not, so the text on either side never runs together.
				flush()
				if b.replay.admit(block, b.binding, b.responses) {
					item, err := encodeReasoningContinuation(block)
					if err != nil {
						return err
					}
					b.messages = append(b.messages, wireMessage{Role: role, ResponsesItems: []json.RawMessage{item}})
				}
				continue
			}
			b.replay.attached(block)
			current.Content += block.Text
			if block.Text != "" {
				current.Parts = append(current.Parts, wirePart{Type: "text", Text: block.Text})
			}
		case seam.ContentBlockImage:
			// Neither endpoint accepts images in assistant content: a model's
			// own image replays as a user-side input_image or as a text note.
			if role != "user" {
				b.assistantImage(block, &current)
				continue
			}
			url, err := imageDataURL(block)
			if err != nil {
				return err
			}
			current.Parts = append(current.Parts, wirePart{Type: "image", ImageURL: url})
		case seam.ContentBlockToolUse:
			call := block.ToolCall
			if role != "assistant" || call == nil || call.ID == "" || call.Name == "" || !jsonObject(call.Arguments) {
				return refuse("invalid_tool_call_history")
			}
			if _, exists := b.calls[call.ID]; exists {
				return refuse("duplicate_tool_call_history")
			}
			b.calls[call.ID] = *call
			b.replay.attached(block)
			if b.responses {
				item, err := encodeResponsesFunctionCall(*call)
				if err != nil {
					return err
				}
				flush()
				b.messages = append(b.messages, wireMessage{Role: role, ResponsesItems: []json.RawMessage{item}})
				continue
			}
			current.ToolCalls = append(current.ToolCalls, wireCall{ID: string(call.ID), Type: "function", Function: wireFunction{Name: call.Name, Arguments: string(call.Arguments)}})
		case seam.ContentBlockToolResult:
			result := block.ToolResult
			// A result may sit in an assistant-role turn: an interrupted turn
			// retains its host-closed outcome in the same content as its call.
			// Both endpoints take it as a tool item, whatever turn carried it.
			if result == nil {
				return refuse("invalid_tool_result_history")
			}
			if _, ok := b.calls[result.ToolCallID]; !ok {
				return refuse("tool_result_call_not_found")
			}
			b.answered[result.ToolCallID] = true
			flush()
			message := wireMessage{Role: "tool", ToolCallID: string(result.ToolCallID), Content: provider.ToolResultText(*result)}
			// A hydrated image goes as media on both endpoints (chat_tool_images.go).
			if err := b.toolResultMessage(&message, *result); err != nil {
				return err
			}
			b.messages = append(b.messages, message)
		default:
			return refuse("unsupported_content_block")
		}
	}
	flush()
	return b.flushGeneratedImages()
}

func jsonObject(raw []byte) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}
