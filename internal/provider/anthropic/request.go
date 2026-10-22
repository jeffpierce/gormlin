package anthropic

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Turn is the provider-neutral turn consumed by the request codec.  Content
// remains canonical seam content; no provider.Message is accepted here.
type Turn struct {
	Role    string
	Content seam.Content
}

// RequestInput is the complete input to one Anthropic Messages request.
// System and Tools are any so this leaf can consume the seam's pending
// ToolDefinition types without duplicating them while the seam leaf lands.
type RequestInput struct {
	Model             string
	Binding           seam.BindingCoordinate
	Capabilities      *seam.ModelCapabilities
	RequestSettings   *seam.ModelRequestSettings
	Effort            string
	MaxTokens         int
	Temperature       *float64
	Messages          []Turn
	System            any
	Tools             any
	Stream            bool
	EnablePromptCache bool
	// Purpose is seam.DispatchRequest.Purpose ("context_compaction" for a host
	// context summary request, which has a fixed output reserve).
	Purpose             string
	ContextSummaryRetry bool
}

// SystemBlock is the provider's text system-block shape.
type SystemBlock struct {
	Type         string        `json:"type,omitempty"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
	// Dynamic blocks change between attempts and must not anchor a stable prefix.
	Dynamic bool `json:"-"`
	// Identity is the subscription route's mandatory first block, which is
	// sent untouched (no cache_control), as in the source client.
	Identity bool `json:"-"`
}

type apiRequest struct {
	Model        string          `json:"model"`
	MaxTokens    int             `json:"max_tokens"`
	Temperature  *float64        `json:"temperature,omitempty"`
	Messages     []apiMessage    `json:"messages"`
	System       []SystemBlock   `json:"system,omitempty"`
	Tools        []apiTool       `json:"tools,omitempty"`
	Stream       bool            `json:"stream"`
	Thinking     *thinkingConfig `json:"thinking,omitempty"`
	OutputConfig *outputConfig   `json:"output_config,omitempty"`
}

type apiMessage struct {
	Role    string            `json:"role"`
	Content []apiContentBlock `json:"content"`
}

type apiContentBlock struct {
	Type         string          `json:"type"`
	Dynamic      bool            `json:"-"`
	Text         *string         `json:"text,omitempty"`
	Thinking     *string         `json:"thinking,omitempty"`
	Signature    string          `json:"signature,omitempty"`
	Data         string          `json:"data,omitempty"`
	ID           string          `json:"id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	Content      json.RawMessage `json:"content,omitempty"`
	IsError      *bool           `json:"is_error,omitempty"`
	Source       *apiImageSource `json:"source,omitempty"`
	CacheControl *cacheControl   `json:"cache_control,omitempty"`
}

type apiTool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"input_schema"`
	CacheControl *cacheControl   `json:"cache_control,omitempty"`
}

// BuildAPIRequest translates canonical turns into the JSON body sent to
// POST /v1/messages.  The six request coordinates remain fields of one body;
// system blocks and tools are never folded into messages.
//
// Ported seams: gormlin-app/internal/provider/anthropic/request/
// build_api_request.go and build_system_blocks.go.  The source request shape
// is retained here while the input side is the clean-room seam.
func BuildAPIRequest(input RequestInput) ([]byte, error) {
	raw, _, err := BuildAPIRequestReport(input)
	return raw, err
}

// BuildAPIRequestReport is BuildAPIRequest plus the decisions the codec logs:
// what happened to temperature, max_tokens and thinking for this exact model.
func BuildAPIRequestReport(input RequestInput) ([]byte, BuildReport, error) {
	body, report, err := buildAPIRequest(input)
	if err != nil {
		return nil, report, err
	}
	if input.EnablePromptCache {
		applyPromptCache(&body)
	}
	raw, err := json.Marshal(body)
	if err == nil && len(raw) > 32_000_000 {
		return nil, report, refuseDetail("request_size_exceeded", fmt.Sprintf("encoded body is %d bytes; the limit is 32000000", len(raw)))
	}
	return raw, report, err
}

// MarshalAPIRequest is an explicit alias for callers that want the operation
// name to describe the returned wire bytes.
func MarshalAPIRequest(input RequestInput) ([]byte, error) {
	return BuildAPIRequest(input)
}

func buildAPIRequest(input RequestInput) (apiRequest, BuildReport, error) {
	var report BuildReport
	if input.Model == "" {
		return apiRequest{}, report, refuseDetail("invalid_request_setting", "model is required")
	}
	if input.MaxTokens <= 0 {
		return apiRequest{}, report, refuseDetail("invalid_request_setting", "max_tokens must be positive")
	}

	messages, err := translateMessages(input.Messages, input.Binding)
	if err != nil {
		return apiRequest{}, report, err
	}
	system, err := buildSystemBlocks(input.System)
	if err != nil {
		return apiRequest{}, report, err
	}
	tools, err := translateTools(input.Tools)
	if err != nil {
		return apiRequest{}, report, err
	}

	report.MaxTokens = clampMaxTokens(input.MaxTokens, input.Capabilities)
	thinking, outputConfig, thinkingDecision, effortDecision, err := thinkingAndEffort(input, report.MaxTokens.Sent)
	if err != nil {
		return apiRequest{}, report, err
	}
	report.Thinking, report.Effort = thinkingDecision, effortDecision
	report.Temperature = decideTemperature(input.Model, input.Temperature, thinking)
	return apiRequest{
		Model: input.Model, MaxTokens: report.MaxTokens.Sent, Temperature: report.Temperature.Sent, Messages: messages,
		System: system, Tools: tools, Stream: input.Stream, Thinking: thinking, OutputConfig: outputConfig,
	}, report, nil
}

// BuildAPIRequestFromContent covers the single-turn caller while retaining the
// same canonical-to-provider path as a multi-turn request.
func BuildAPIRequestFromContent(model string, maxTokens int, content seam.Content, system any, tools any, stream bool) ([]byte, error) {
	return BuildAPIRequest(RequestInput{
		Model: model, MaxTokens: maxTokens,
		Messages: []Turn{{Role: "user", Content: content}},
		System:   system, Tools: tools, Stream: stream,
	})
}

// TurnsFromCanonical splits ONE canonical content value into ordered provider
// turns. This is the redispatch shape of the host tool loop
// (internal/message/toolloop.go): the operation's Input accumulates
// [user text..., tool_use, tool_result, ...] in one seam.Content, but the
// provider wire requires tool_use inside an ASSISTANT message and tool_result
// inside the FOLLOWING user message. translateMessages assumes one role per
// turn, so without this split a tool_use block would land inside a user
// message and the provider would reject the request — the wave-4 join proved
// the two leaves do not compose without it. Text and tool_result blocks are
// user content; tool_use blocks are assistant content; consecutive blocks of
// the same role coalesce into one turn.
func TurnsFromCanonical(content seam.Content) []Turn {
	var turns []Turn
	appendBlock := func(role string, b seam.ContentBlock) {
		if n := len(turns); n > 0 && turns[n-1].Role == role {
			turns[n-1].Content.Blocks = append(turns[n-1].Content.Blocks, b)
			return
		}
		turns = append(turns, Turn{Role: role, Content: seam.Content{Blocks: []seam.ContentBlock{b}}})
	}
	for _, b := range content.Blocks {
		role := "user"
		if b.Type == seam.ContentBlockToolUse {
			role = "assistant"
		}
		appendBlock(role, b)
	}
	return turns
}

// TurnsFromTranscript projects the canonical transcript into ordered provider
// turns.  The transcript entry's Input is the user turn and Response, when
// present, is the assistant turn.
func TurnsFromTranscript(transcript seam.Transcript) []Turn {
	turns := make([]Turn, 0, len(transcript.Entries)*2)
	for _, entry := range transcript.Entries {
		if entry.WorkingTurns != nil {
			turns = append(turns, TurnsFromWorkingSequence(*entry.WorkingTurns)...)
			continue
		}
		turns = append(turns, Turn{Role: "user", Content: entry.Input})
		if entry.Response != nil {
			turns = append(turns, Turn{Role: "assistant", Content: *entry.Response})
		}
	}
	return turns
}

// translateMessages preserves the source translator's important boundary:
// tool results are emitted as user content, and an assistant turn is split at
// a result so later assistant content is a continuation.
//
// Ported from gormlin-app/internal/provider/anthropic/request/
// translate_messages.go.  Its appendToolMessageWithCapabilities entry is at
// source line 32; the clean-room helper below retains that coalescing seam.
func translateMessages(turns []Turn, binding seam.BindingCoordinate) ([]apiMessage, error) {
	messages := make([]apiMessage, 0, len(turns))
	for turnIndex, turn := range turns {
		if turn.Role != "user" && turn.Role != "assistant" {
			return nil, refuseDetail("unsupported_turn_role", fmt.Sprintf("turn %d has role %q", turnIndex, turn.Role))
		}

		current := make([]apiContentBlock, 0, len(turn.Content.Blocks))
		toolResults := make([]apiContentBlock, 0)
		afterToolResult := false
		for blockIndex, block := range turn.Content.Blocks {
			if block.Type == seam.ContentBlockReasoning && turn.Role != "assistant" {
				return nil, refuseDetail("invalid_reasoning_continuation", fmt.Sprintf("turn %d block %d has thinking outside the assistant role", turnIndex, blockIndex))
			}
			translated, err := translateContentBlock(assistantMediaAsNote(turn.Role, block), binding)
			if err != nil {
				return nil, fmt.Errorf("anthropic request: turn %d block %d: %w", turnIndex, blockIndex, err)
			}
			translated.Dynamic = block.HostPromptMetadata

			if block.Type == seam.ContentBlockToolResult {
				if !afterToolResult {
					appendMessage(&messages, turn.Role, current)
					current = nil
					afterToolResult = true
				}
				toolResults = append(toolResults, translated)
				continue
			}

			if afterToolResult {
				appendToolMessageWithCapabilities(&messages, toolResults)
				toolResults = nil
				afterToolResult = false
			}
			current = append(current, translated)
		}

		if afterToolResult {
			appendToolMessageWithCapabilities(&messages, toolResults)
		}
		appendMessage(&messages, turn.Role, current)
	}
	return messages, nil
}

func appendMessage(messages *[]apiMessage, role string, content []apiContentBlock) {
	if len(content) == 0 {
		return
	}
	*messages = append(*messages, apiMessage{Role: role, Content: content})
}

// appendToolMessageWithCapabilities keeps every adjacent tool_result in one
// provider user message.  This is intentionally capability-neutral: the
// canonical ToolResult content is already normalized by the seam.
func appendToolMessageWithCapabilities(messages *[]apiMessage, content []apiContentBlock) {
	if len(content) == 0 {
		return
	}
	if len(*messages) > 0 && (*messages)[len(*messages)-1].Role == "user" {
		(*messages)[len(*messages)-1].Content = append((*messages)[len(*messages)-1].Content, content...)
		return
	}
	appendMessage(messages, "user", content)
}
