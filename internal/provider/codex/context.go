package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextPacket wraps the current input only when it needs structure: images
// travel as typed app-server inputs addressed by slot, harness recovery text
// rides beside the person's words, and a new thread the message authority
// prepared starts from the saved summary and the conversation so far (see
// threadSeed). A resumed thread holds Codex's own (compacted) history and gets
// only the current input. Plain text goes as plain text.
type contextPacket struct {
	Type              string           `json:"type"`
	HistoricalSummary string           `json:"historical_summary,omitempty"`
	ConversationNote  string           `json:"conversation_note,omitempty"`
	ConversationSoFar []contextMessage `json:"conversation_so_far,omitempty"`
	HarnessRecovery   string           `json:"harness_recovery,omitempty"`
	CurrentUserInput  contextMessage   `json:"current_user_input"`
	ImageInputNote    string           `json:"image_input_note,omitempty"`
}

type contextMessage struct {
	Role    string        `json:"role"`
	Content *seam.Content `json:"content"`
}

// buildBoundedContextInputs projects the request for turn/start: a prepared
// new thread's starting context, then the current input, whose verified
// images travel as app-server image inputs after a slot map, shrunk until the
// request fits the transport frame. A request that still cannot fit is a
// named local refusal.
func buildBoundedContextInputs(ctx context.Context, req seam.DispatchRequest,
	frameBytes int) ([]appserver.UserInput, contextImportReport, error) {
	var report contextImportReport
	seed, err := seedFrom(req)
	if err != nil {
		return nil, report, nativeContextImportError{cause: err}
	}
	report.HistoryEntriesSent, report.HistoryImageNotes, report.HistoryPartsOmitted = seed.entries, seed.imageNotes, seed.partsOmitted
	report.HistoryGoalBlocksOmitted = seed.goalBlocksOmitted
	report.HistoryDocumentHandles = seed.documentHandles
	currentReq := req
	if seed.carries() {
		currentReq.ContextSummary = "" // the summary goes ahead of the conversation, not inside the current input
	}
	packet, plain, err := buildContextPacket(req.History, currentReq.CurrentPromptInput(), seed)
	if err != nil {
		return nil, report, nativeContextImportError{cause: err}
	}
	if packet == nil {
		escaped, _ := json.Marshal(plain)
		_, _, report.RequestBytes, err = fitImageInputs(ctx, len(escaped), nil, frameBytes)
		if err != nil {
			return nil, report, err
		}
		return appserver.TextInput(plain), report, nil
	}
	images, err := projectContextImages(packet)
	if err != nil {
		return nil, report, nativeContextImportError{cause: err}
	}
	text, err := marshalContext(*packet)
	if err != nil {
		return nil, report, nativeContextImportError{cause: err}
	}
	escaped, _ := json.Marshal(text) // the packet travels as one JSON string
	images, report.ImagesReencoded, report.RequestBytes, err = fitImageInputs(ctx, len(escaped), images, frameBytes)
	if err != nil {
		return nil, report, err
	}
	inputs := appserver.TextInput(text)
	return append(inputs, images...), report, nil
}

func buildContextPacket(history seam.Transcript, current seam.Content, seed threadSeed) (*contextPacket, string, error) {
	current = projectUnsupportedContextBlocks(current, nil, nil)
	if err := validateContextContent(current, "current_user_input"); err != nil {
		return nil, "", err
	}
	recovery := ""
	if history.Recovery != nil {
		recovery = history.Recovery.Text
	}
	if allText(current) && recovery == "" && !seed.carries() {
		return nil, joinText(current), nil
	}
	return &contextPacket{
		Type:              "gormlin.codex.context.v1",
		HistoricalSummary: seed.summary,
		ConversationNote:  seed.note(),
		ConversationSoFar: seed.messages,
		HarnessRecovery:   recovery,
		CurrentUserInput:  contextMessage{Role: "user", Content: contentPointer(current)},
	}, "", nil
}

// Native Codex accepts images as typed inputs but not audio, documents, or
// resource blocks. Reuse the provider's explicit attachment-reference text
// fallback in the disposable context projection; the canonical transcript is
// never rewritten and the model is never told it received unsupported media.
func projectUnsupportedContextBlocks(content seam.Content, original *seam.ToolResultArtifactRef, userSeed *threadSeed) seam.Content {
	content = cloneContextContent(content)
	for i := range content.Blocks {
		block := &content.Blocks[i]
		if block.ToolResult != nil {
			result := *block.ToolResult
			if supplement, compact := provider.MCPModelSupplement(result.Metadata, result.OriginalResult, true); compact {
				// This packet is serialized directly. Don't replay the operator
				// metadata (including each block's copy of the artifact).
				result.Metadata, result.StructuredContent, result.OriginalResult = nil, nil, nil
				result.Content = projectUnsupportedContextBlocks(result.Content, nil, nil)
				for j := range result.Content.Blocks {
					if result.Content.Blocks[j].Type == seam.ContentBlockText {
						result.Content.Blocks[j].Data = nil
					}
				}
				if supplement != "" {
					result.Content.Blocks = append(result.Content.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: supplement})
				}
			} else {
				result.Content = projectUnsupportedContextBlocks(result.Content, result.OriginalResult, nil)
			}
			block.ToolResult = &result
			continue
		}
		if userSeed != nil && block.Type == seam.ContentBlockDocument {
			if note := earlierDocumentNote(*block); note != "" {
				userSeed.documentHandles++
				*block = seam.ContentBlock{Type: seam.ContentBlockText, Text: note}
				continue
			}
		}
		switch block.Type {
		case seam.ContentBlockAudio, seam.ContentBlockDocument, seam.ContentBlockResource,
			seam.ContentBlockResourceLink, seam.ContentBlockOpaque:
			text := provider.ToolBlockText(*block, original)
			if (block.URI == "" || block.Type == seam.ContentBlockOpaque) && original != nil {
				text += "\n" + provider.ToolResultReadInstruction(*original)
			}
			*block = seam.ContentBlock{Type: seam.ContentBlockText, Text: text}
		}
	}
	return content
}

type nativeContextImportError struct{ cause error }

func (e nativeContextImportError) Error() string { return e.cause.Error() }
func (e nativeContextImportError) Unwrap() error { return e.cause }
func (e nativeContextImportError) DispatchCause() seam.UnderlyingCause {
	// A closed reason selects the fixed refusal sentence instead of the generic
	// "could not be prepared"; the exact projection error stays in Message.
	text, reason := e.cause.Error(), "invalid_history_item"
	switch {
	case strings.Contains(text, "codex image") || strings.Contains(text, "image block"):
		reason = "image_data_invalid"
	case strings.Contains(text, "unsupported role"):
		reason = "unsupported_turn_role"
	case strings.Contains(text, "unsupported"):
		reason = "unsupported_content_block"
	}
	return seam.UnderlyingCause{Source: "provider.codex.context", Type: "context_projection_failed", Reason: reason, Message: text}
}

func allText(c seam.Content) bool {
	for _, block := range c.Blocks {
		if block.Type != seam.ContentBlockText {
			return false
		}
	}
	return true
}

func joinText(c seam.Content) string {
	parts := make([]string, 0, len(c.Blocks))
	for _, block := range c.Blocks {
		parts = append(parts, block.Text)
	}
	return strings.Join(parts, "\n\n")
}

func marshalContext(packet contextPacket) (string, error) {
	b, err := json.Marshal(packet)
	if err != nil {
		return "", fmt.Errorf("codex context: marshal data packet: %w", err)
	}
	return string(b), nil
}

func validateContextContent(c seam.Content, path string) error {
	for i, block := range c.Blocks {
		blockPath := fmt.Sprintf("%s.blocks[%d]", path, i)
		switch block.Type {
		case seam.ContentBlockText, seam.ContentBlockReasoning:
			if block.MediaType != "" || block.URI != "" {
				return fmt.Errorf("codex context: unsupported media at %s", blockPath)
			}
		case seam.ContentBlockToolUse:
			if block.MediaType != "" || block.URI != "" {
				return fmt.Errorf("codex context: unsupported media at %s", blockPath)
			}
		case seam.ContentBlockToolResult:
			if block.MediaType != "" || block.URI != "" {
				return fmt.Errorf("codex context: unsupported media at %s", blockPath)
			}
			if block.ToolResult != nil {
				if err := validateContextContent(block.ToolResult.Content, blockPath+".tool_result.content"); err != nil {
					return err
				}
			}
		case seam.ContentBlockImage:
			// Image bytes are validated and projected into typed native inputs
			// after this provider-neutral packet has been assembled.
		default:
			return fmt.Errorf("codex context: unsupported content block %q at %s", block.Type, blockPath)
		}
	}
	return nil
}
