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
	ToolName     string          `json:"tool_name,omitempty"` // tool_reference
	Content      json.RawMessage `json:"content,omitempty"`
	IsError      *bool           `json:"is_error,omitempty"`
	Source       *apiImageSource `json:"source,omitempty"`
	Title        string          `json:"title,omitempty"`
	CacheControl *cacheControl   `json:"cache_control,omitempty"`
}

type apiTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
	// DeferLoading keeps the definition out of the model's context until a
	// tool_reference loads it; it may not carry cache_control.
	DeferLoading bool          `json:"defer_loading,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

// BuildAPIRequestReport translates canonical turns into the JSON body sent to
// POST /v1/messages, with the decisions the codec logs: what happened to
// temperature, max_tokens and thinking for this exact model. The six request
// coordinates remain fields of one body; system blocks and tools are never
// folded into messages.
//
// Ported seams: the earlier implementation's build_api_request and
// build_system_blocks.  The source request shape
// is retained here while the input side is the clean-room seam.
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

func buildAPIRequest(input RequestInput) (apiRequest, BuildReport, error) {
	var report BuildReport
	if input.Model == "" {
		return apiRequest{}, report, refuseDetail("invalid_request_setting", "model is required")
	}
	if input.MaxTokens <= 0 {
		return apiRequest{}, report, refuseDetail("invalid_request_setting", "max_tokens must be positive")
	}

	images := newGeneratedImages(input.Capabilities)
	messages, err := translateMessages(input.Messages, input.Binding, images, &report.Omitted)
	report.GeneratedImages = images.tally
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

// TurnsFromCanonical splits ONE canonical content value into ordered provider
// turns. This is the redispatch shape of the host tool loop
// (internal/message/toolloop.go): the operation's Input accumulates
// [user text..., tool_use, tool_result, ...] in one seam.Content, but the
// provider wire requires tool_use inside an ASSISTANT message and tool_result
// inside the FOLLOWING user message. translateMessages assumes one role per
// turn, so without this split a tool_use block would land inside a user
// message and the provider would reject the request — joining them proved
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
// Ported from the earlier implementation's translate_messages.  Its
// appendToolMessageWithCapabilities entry is the coalescing seam the
// clean-room helper below retains.
func translateMessages(turns []Turn, binding seam.BindingCoordinate, images *generatedImages, omitted *OmittedParts) ([]apiMessage, error) {
	messages := make([]apiMessage, 0, len(turns))
	for turnIndex, turn := range turns {
		if turn.Role != "user" && turn.Role != "assistant" {
			return nil, refuseDetail("unsupported_turn_role", fmt.Sprintf("turn %d has role %q", turnIndex, turn.Role))
		}

		current := make([]apiContentBlock, 0, len(turn.Content.Blocks))
		toolResults := make([]apiContentBlock, 0)
		afterToolResult := false
		lead := "" // white space waiting for the text after it (foldBlank)
		for blockIndex, block := range turn.Content.Blocks {
			if block.Type == seam.ContentBlockReasoning && turn.Role != "assistant" {
				return nil, refuseDetail("invalid_reasoning_continuation", fmt.Sprintf("turn %d block %d has thinking outside the assistant role", turnIndex, blockIndex))
			}
			images.track(block)
			var send bool
			if block, send = omitted.strip(block); !send {
				continue
			}
			if block, lead, send = omitted.foldBlank(turn.Role, block, lead, current); !send {
				continue
			}
			if turn.Role == "assistant" && block.Type == seam.ContentBlockImage {
				var keep bool
				if block, keep = images.assistantImage(block); !keep {
					continue // goes in a user message after this turn (request_generated_images.go)
				}
			}
			translated, err := translateContentBlock(block, binding)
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
		images.flush(&messages)
	}
	images.finish(&messages)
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
