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

// The app-server has no native transcript import; historical content remains
// data under historical_messages while typed image inputs stay native.
type contextPacket struct {
	Type               string           `json:"type"`
	HistoryNote        string           `json:"history_note,omitempty"`
	HistoricalMessages []contextMessage `json:"historical_messages"`
	HarnessRecovery    string           `json:"harness_recovery,omitempty"`
	CurrentUserInput   contextMessage   `json:"current_user_input"`
	ImageInputNote     string           `json:"image_input_note,omitempty"`
}

type contextMessage struct {
	Role       string        `json:"role"`
	MessageID  seam.OpaqueID `json:"message_id,omitempty"`
	Generation int           `json:"message_generation,omitempty"`
	Content    *seam.Content `json:"content"`
	entry      int
}

// buildContextInputs projects one immutable transcript snapshot plus current
// input. Verified images travel as app-server image inputs after a slot map.
func buildContextInputs(history seam.Transcript, current seam.Content, importHistory bool) ([]appserver.UserInput, error) {
	inputs, _, err := buildBoundedContextInputs(context.Background(), history, current, importHistory, newImportBudget(0, ""), appserver.MaxRequestParamsBytes)
	return inputs, err
}

// buildBoundedContextInputs is the dispatch path: an import is bounded to the
// model window, and images are shrunk until the request fits the transport
// frame. A request that still cannot fit is a named local refusal.
func buildBoundedContextInputs(ctx context.Context, history seam.Transcript, current seam.Content, importHistory bool, budget importBudget,
	frameBytes int) ([]appserver.UserInput, contextImportReport, error) {
	var report contextImportReport
	packet, plain, err := buildContextPacket(history, current, importHistory)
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
	if importHistory {
		report = boundHistory(packet, budget)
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

// buildContextInput remains a text-only helper for callers and older tests.
func buildContextInput(history seam.Transcript, current seam.Content, importHistory bool) (string, error) {
	inputs, err := buildContextInputs(history, current, importHistory)
	if err != nil {
		return "", err
	}
	if len(inputs) != 1 || inputs[0].Type != "text" {
		return "", fmt.Errorf("codex context: native image inputs require typed app-server input")
	}
	return inputs[0].Text, nil
}

func buildContextPacket(history seam.Transcript, current seam.Content, importHistory bool) (*contextPacket, string, error) {
	current = projectUnsupportedContextBlocks(current, nil)
	if err := validateContextContent(current, "current_user_input"); err != nil {
		return nil, "", err
	}
	recovery := ""
	if history.Recovery != nil {
		recovery = history.Recovery.Text
	}
	if !importHistory {
		if allText(current) && recovery == "" {
			return nil, joinText(current), nil
		}
		return &contextPacket{
			Type:             "gormlin.codex.context.v1",
			HarnessRecovery:  recovery,
			CurrentUserInput: contextMessage{Role: "user", Content: contentPointer(current)},
		}, "", nil
	}

	messages := make([]contextMessage, 0, len(history.Entries)*2)
	for i, entry := range history.Entries {
		if entry.WorkingTurns != nil {
			for j, workingTurn := range entry.WorkingTurns.Turns {
				role := string(workingTurn.Role)
				if role != string(seam.WorkingTurnUser) && role != string(seam.WorkingTurnAssistant) {
					return nil, "", fmt.Errorf("codex context: historical_messages[%d].working_turns[%d] has unsupported role %q", i, j, role)
				}
				path := fmt.Sprintf("historical_messages[%d].working_turns[%d]", i, j)
				content := projectUnsupportedContextBlocks(stripHostNotices(workingTurn.Content), nil)
				if err := validateContextContent(content, path); err != nil {
					return nil, "", err
				}
				messages = append(messages, contextMessage{
					Role: role, MessageID: entry.MessageID, Generation: entry.MessageGeneration, entry: i,
					Content: &content,
				})
			}
			continue
		}
		input := projectUnsupportedContextBlocks(entry.Input, nil)
		if err := validateContextContent(input, fmt.Sprintf("historical_messages[%d].input", i)); err != nil {
			return nil, "", err
		}
		messages = append(messages, contextMessage{
			Role: "user", MessageID: entry.MessageID, Generation: entry.MessageGeneration, entry: i,
			Content: contentPointer(input),
		})
		if entry.Response == nil {
			messages = append(messages, contextMessage{
				Role: "assistant", MessageID: entry.MessageID, Generation: entry.MessageGeneration, entry: i,
				Content: nil,
			})
			continue
		}
		response := projectUnsupportedContextBlocks(stripHostNotices(*entry.Response), nil)
		if err := validateContextContent(response, fmt.Sprintf("historical_messages[%d].response", i)); err != nil {
			return nil, "", err
		}
		messages = append(messages, contextMessage{
			Role: "assistant", MessageID: entry.MessageID, Generation: entry.MessageGeneration, entry: i,
			Content: contentPointer(response),
		})
	}
	return &contextPacket{
		Type:               "gormlin.codex.context.v1",
		HistoricalMessages: messages,
		HarnessRecovery:    recovery,
		CurrentUserInput:   contextMessage{Role: "user", Content: contentPointer(current)},
	}, "", nil
}

// Native Codex accepts images as typed inputs but not audio, documents, or
// resource blocks. Reuse the provider's explicit attachment-reference text
// fallback in the disposable context projection; the canonical transcript is
// never rewritten and the model is never told it received unsupported media.
func projectUnsupportedContextBlocks(content seam.Content, original *seam.ToolResultArtifactRef) seam.Content {
	content = cloneContextContent(content)
	for i := range content.Blocks {
		block := &content.Blocks[i]
		if block.ToolResult != nil {
			result := *block.ToolResult
			result.Content = projectUnsupportedContextBlocks(result.Content, result.OriginalResult)
			block.ToolResult = &result
			continue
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
