package ollama

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const requestObservationMessageLimit = 32

type requestMessageObservation struct {
	Index                        int
	Role                         string
	RoleKnown                    bool
	ContentBytes                 int
	ContentHash                  [32]byte
	ThinkingBytes, ToolCallCount int
	ToolNamePresent              bool
}

type textObservation struct {
	Bytes                  int
	NonTextBlocks          int
	FailedTextBlocks       int
	TextProjectionComplete bool
	Hash                   [32]byte
}

type requestObservation struct {
	Messages              []requestMessageObservation
	MessageCount          int
	OmittedCount          int
	EncodedBytes          int
	EncodedHash           [32]byte
	DispatchInput         textObservation
	PreparedCurrentPrompt textObservation
	PreparedPromptSource  string
	HostContext           textObservation
	HostContextPresent    bool
	Purpose               string

	ToolDefinitionCount, ToolDefinitionBytes, ReplayMarkersStripped int
}

func observePreparedRequest(messages []wireMessage, encoded []byte, acceptedInput, currentPrompt seam.Content, promptSource, hostContext, purpose string) *requestObservation {
	observation := &requestObservation{
		MessageCount:          len(messages),
		EncodedBytes:          len(encoded),
		EncodedHash:           sha256.Sum256(encoded),
		DispatchInput:         observeContentText(acceptedInput),
		PreparedCurrentPrompt: observeContentText(currentPrompt),
		PreparedPromptSource:  promptSource,
		HostContext:           observeTextString(hostContext),
		HostContextPresent:    hostContext != "",
		Purpose:               safePurpose(purpose),
	}
	indices := requestObservationIndices(len(messages))
	observation.OmittedCount = len(messages) - len(indices)
	observation.Messages = make([]requestMessageObservation, 0, len(indices))
	for _, index := range indices {
		message := messages[index]
		role, roleKnown := safeWireRole(message.Role)
		observation.Messages = append(observation.Messages, requestMessageObservation{
			Index: index, Role: role, RoleKnown: roleKnown, ContentBytes: len(message.Content),
			ContentHash:   sha256.Sum256([]byte(message.Content)),
			ThinkingBytes: len(message.Thinking), ToolCallCount: len(message.ToolCalls), ToolNamePresent: message.ToolName != "",
		})
	}
	return observation
}

func firstUserPrompt(turns *seam.WorkingTurnSequence) (seam.Content, string) {
	for _, turn := range turns.Turns {
		if turn.Role == seam.WorkingTurnUser {
			return turn.Content, "first_user_turn_in_current_working_sequence"
		}
	}
	return seam.Content{}, "unavailable_no_user_turn"
}

func observeContentText(content seam.Content) textObservation {
	hash := sha256.New()
	result := textObservation{TextProjectionComplete: true}
	for _, block := range content.Blocks {
		if block.Type != seam.ContentBlockText {
			result.NonTextBlocks++
			continue
		}
		text, err := canonicalText(block)
		if err != nil {
			result.FailedTextBlocks++
			result.TextProjectionComplete = false
			continue
		}
		_, _ = hash.Write([]byte(text))
		result.Bytes += len(text)
	}
	copy(result.Hash[:], hash.Sum(nil))
	return result
}

func observeTextString(value string) textObservation {
	return textObservation{Bytes: len(value), Hash: sha256.Sum256([]byte(value))}
}

func safeWireRole(role string) (string, bool) {
	switch role {
	case "system", "user", "assistant", "tool":
		return role, true
	default:
		// Outside the closed set: the wire value itself, bounded.
		if len(role) > 64 {
			role = role[:64]
		}
		return role, false
	}
}

func safePurpose(purpose string) string {
	switch purpose {
	case "", "ordinary", "context_compaction":
		return purpose
	default:
		return "other"
	}
}

func requestObservationIndices(total int) []int {
	if total <= requestObservationMessageLimit {
		indices := make([]int, total)
		for i := range indices {
			indices[i] = i
		}
		return indices
	}
	indices := make([]int, 0, requestObservationMessageLimit)
	for i := 0; i < requestObservationMessageLimit/2; i++ {
		indices = append(indices, i)
	}
	for i := total - requestObservationMessageLimit/2; i < total; i++ {
		indices = append(indices, i)
	}
	return indices
}

func (o *requestObservation) log(log *slog.Logger) {
	groups := make([]slog.Attr, 0, len(o.Messages))
	for _, message := range o.Messages {
		groups = append(groups, slog.Group("message_"+strconv.Itoa(message.Index),
			"index", message.Index,
			"role", message.Role,
			"role_known", message.RoleKnown,
			"content_bytes", message.ContentBytes,
			"content_sha256", hex.EncodeToString(message.ContentHash[:]),
			"thinking_bytes", message.ThinkingBytes,
			"tool_call_count", message.ToolCallCount,
			"tool_name_present", message.ToolNamePresent,
		))
	}
	log.Debug("ollama prepared message observation",
		"receipt", true,
		"boundary", "prepared_request_before_transport",
		"dispatch_command_input_scope", "adapter_dispatch_request",
		"message_count", o.MessageCount,
		"message_descriptors_omitted", o.OmittedCount,
		"purpose", o.Purpose,
		"encoded_request_bytes", o.EncodedBytes,
		"encoded_request_sha256", hex.EncodeToString(o.EncodedHash[:]),
		"dispatch_current_command_text_bytes", o.DispatchInput.Bytes,
		"dispatch_current_command_text_sha256", hex.EncodeToString(o.DispatchInput.Hash[:]),
		"dispatch_current_command_non_text_block_count", o.DispatchInput.NonTextBlocks,
		"dispatch_current_command_text_projection_complete", o.DispatchInput.TextProjectionComplete,
		"dispatch_current_command_failed_text_block_count", o.DispatchInput.FailedTextBlocks,
		"prepared_current_prompt_text_bytes", o.PreparedCurrentPrompt.Bytes,
		"prepared_current_prompt_text_sha256", hex.EncodeToString(o.PreparedCurrentPrompt.Hash[:]),
		"prepared_current_prompt_non_text_block_count", o.PreparedCurrentPrompt.NonTextBlocks,
		"prepared_current_prompt_text_projection_complete", o.PreparedCurrentPrompt.TextProjectionComplete,
		"prepared_current_prompt_failed_text_block_count", o.PreparedCurrentPrompt.FailedTextBlocks,
		"prepared_current_prompt_source", o.PreparedPromptSource,
		"host_context_instructions_present", o.HostContextPresent,
		"host_context_instructions_text_bytes", o.HostContext.Bytes,
		"host_context_instructions_text_sha256", hex.EncodeToString(o.HostContext.Hash[:]),
		"tool_definition_count", o.ToolDefinitionCount,
		"tool_definition_bytes", o.ToolDefinitionBytes,
		"replay_control_markers_stripped", o.ReplayMarkersStripped,
		"messages", slog.GroupValue(groups...),
	)
}

func (o *requestObservation) observeTools(tools []wireTool, replayStripped int) {
	o.ToolDefinitionCount, o.ReplayMarkersStripped = len(tools), replayStripped
	if len(tools) > 0 {
		if raw, err := json.Marshal(tools); err == nil {
			o.ToolDefinitionBytes = len(raw)
		}
	}
}
