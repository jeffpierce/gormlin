package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectRecoveryItems translates the installed camelCase ThreadItem union at
// the provider boundary. It never executes an observed tool item and never
// carries a raw provider object in canonical ContentBlock.Data.
func projectRecoveryItems(items []json.RawMessage) (*seam.Content, []string, error) {
	blocks := make([]seam.ContentBlock, 0, len(items))
	unsupported := map[string]struct{}{}
	toolIndex := 0
	for index, raw := range items {
		item, kind, id, err := recoveryObject(raw)
		if err != nil {
			return nil, nil, fmt.Errorf("recovery item %d malformed", index)
		}
		switch kind {
		case "agentMessage":
			text, err := requiredString(item, "text")
			if err != nil {
				return nil, nil, fmt.Errorf("agentMessage malformed: %w", err)
			}
			blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: text})
		case "reasoning":
			if err := appendReasoning(&blocks, item); err != nil {
				return nil, nil, err
			}
		case "userMessage":
			// This is corroborating input evidence, not another assistant block.
		case "commandExecution":
			call, result, err := projectCommand(item, id, toolIndex)
			if err != nil {
				return nil, nil, err
			}
			toolIndex++
			blocks = append(blocks,
				seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call},
				seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &result},
			)
		case "mcpToolCall":
			call, result, extra, err := projectMCP(item, id, toolIndex)
			if err != nil {
				return nil, nil, err
			}
			toolIndex++
			for key := range extra {
				unsupported[key] = struct{}{}
			}
			blocks = append(blocks,
				seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call},
				seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &result},
			)
		default:
			if !appendExtraRecoveryItem(&blocks, item, kind, id, &toolIndex) {
				unsupported[kind] = struct{}{}
			}
		}
	}
	out := &seam.Content{Blocks: blocks}
	result := make([]string, 0, len(unsupported))
	for kind := range unsupported {
		result = append(result, kind)
	}
	sort.Strings(result)
	return out, result, nil
}

func recoveryObject(raw json.RawMessage) (map[string]json.RawMessage, string, string, error) {
	var item map[string]json.RawMessage
	if json.Unmarshal(raw, &item) != nil || item == nil {
		return nil, "", "", fmt.Errorf("item is not an object")
	}
	kind, err := requiredString(item, "type")
	if err != nil {
		return nil, "", "", err
	}
	if kind == "" {
		return nil, "", "", fmt.Errorf("empty type")
	}
	id, err := requiredString(item, "id")
	if err != nil {
		return nil, "", "", err
	}
	if id == "" {
		return nil, "", "", fmt.Errorf("empty id")
	}
	return item, kind, id, nil
}
func requiredString(item map[string]json.RawMessage, name string) (string, error) {
	raw, ok := item[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", fmt.Errorf("missing %s", name)
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", fmt.Errorf("%s is not a string", name)
	}
	return value, nil
}
func optionalString(item map[string]json.RawMessage, name string) (string, error) {
	raw, ok := item[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", nil
	}
	return requiredString(item, name)
}
func appendReasoning(blocks *[]seam.ContentBlock, item map[string]json.RawMessage) error {
	for _, field := range []string{"summary", "content"} {
		raw, ok := item[field]
		if !ok {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fmt.Errorf("reasoning malformed: %s is null", field)
		}
		var values []string
		if json.Unmarshal(raw, &values) != nil {
			return fmt.Errorf("reasoning malformed: %s is not a string array", field)
		}
		for _, value := range values {
			*blocks = append(*blocks, seam.ContentBlock{
				Type: seam.ContentBlockReasoning,
				Text: value,
			})
		}
	}
	return nil
}

func projectCommand(item map[string]json.RawMessage, id string, index int) (seam.ToolCall, seam.ToolResult, error) {
	command, err := requiredString(item, "command")
	if err != nil {
		return seam.ToolCall{}, seam.ToolResult{}, fmt.Errorf("commandExecution malformed: %w", err)
	}
	cwd, err := requiredString(item, "cwd")
	if err != nil {
		return seam.ToolCall{}, seam.ToolResult{}, fmt.Errorf("commandExecution malformed: %w", err)
	}
	status, err := requiredString(item, "status")
	if err != nil || !oneOf(status, "inProgress", "completed", "failed", "declined") {
		return seam.ToolCall{}, seam.ToolResult{}, fmt.Errorf("commandExecution malformed: status")
	}
	if raw, ok := item["commandActions"]; !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '[' {
		return seam.ToolCall{}, seam.ToolResult{}, fmt.Errorf("commandExecution malformed: commandActions")
	}
	args, _ := json.Marshal(map[string]string{"command": command, "cwd": cwd})
	text, err := commandResultText(item, status)
	if err != nil {
		return seam.ToolCall{}, seam.ToolResult{}, err
	}
	call := seam.ToolCall{ID: seam.OpaqueID(id), Name: "native.command_execution", Arguments: args, Index: index}
	result := seam.ToolResult{
		ToolCallID: seam.OpaqueID(id),
		Content:    seam.TextContent(text),
		IsError:    status == "failed" || status == "declined",
	}
	return call, result, nil
}

func commandResultText(item map[string]json.RawMessage, status string) (string, error) {
	output, err := optionalString(item, "aggregatedOutput")
	if err != nil {
		return "", fmt.Errorf("commandExecution malformed: aggregatedOutput")
	}
	parts := []string{}
	if output != "" {
		parts = append(parts, output)
	}
	parts = append(parts, "status="+status)
	for _, field := range []string{"exitCode", "durationMs"} {
		if raw, ok := item[field]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			var number json.Number
			if json.Unmarshal(raw, &number) != nil {
				return "", fmt.Errorf("commandExecution malformed: %s", field)
			}
			parts = append(parts, field+"="+number.String())
		}
	}
	return strings.Join(parts, "\n"), nil
}

func projectMCP(item map[string]json.RawMessage, id string, index int) (seam.ToolCall, seam.ToolResult, map[string]struct{}, error) {
	server, err := requiredString(item, "server")
	if err != nil {
		return seam.ToolCall{}, seam.ToolResult{}, nil, fmt.Errorf("mcpToolCall malformed: server")
	}
	tool, err := requiredString(item, "tool")
	if err != nil {
		return seam.ToolCall{}, seam.ToolResult{}, nil, fmt.Errorf("mcpToolCall malformed: tool")
	}
	status, err := requiredString(item, "status")
	if err != nil || !oneOf(status, "inProgress", "completed", "failed") {
		return seam.ToolCall{}, seam.ToolResult{}, nil, fmt.Errorf("mcpToolCall malformed: status")
	}
	args, ok := item["arguments"]
	if !ok || !json.Valid(args) {
		return seam.ToolCall{}, seam.ToolResult{}, nil, fmt.Errorf("mcpToolCall malformed: arguments")
	}
	texts, unsupported, isError, err := mcpResultText(item, status)
	if err != nil {
		return seam.ToolCall{}, seam.ToolResult{}, nil, err
	}
	call := seam.ToolCall{
		ID: seam.OpaqueID(id), Name: "native.mcp." + server + "." + tool,
		Arguments: append(json.RawMessage(nil), args...), Index: index,
	}
	if len(texts) == 0 {
		texts = []string{"status=" + status}
	} else {
		texts = append(texts, "status="+status)
	}
	if raw, ok := item["durationMs"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		var number json.Number
		if json.Unmarshal(raw, &number) != nil {
			return seam.ToolCall{}, seam.ToolResult{}, nil, fmt.Errorf("mcpToolCall malformed: durationMs")
		}
		texts = append(texts, "durationMs="+number.String())
	}
	result := seam.ToolResult{
		ToolCallID: seam.OpaqueID(id),
		Content:    seam.TextContent(strings.Join(texts, "\n")),
		IsError:    isError || status == "failed",
	}
	return call, result, unsupported, nil
}

func mcpResultText(item map[string]json.RawMessage, status string) ([]string, map[string]struct{}, bool, error) {
	texts := []string{}
	unsupported := map[string]struct{}{}
	isError := false
	if raw, ok := item["result"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		var result map[string]json.RawMessage
		if json.Unmarshal(raw, &result) != nil || result == nil {
			return nil, nil, false, fmt.Errorf("mcpToolCall malformed: result")
		}
		content, ok := result["content"]
		if !ok {
			return nil, nil, false, fmt.Errorf("mcpToolCall malformed: result.content")
		}
		var entries []json.RawMessage
		if json.Unmarshal(content, &entries) != nil {
			return nil, nil, false, fmt.Errorf("mcpToolCall malformed: result.content")
		}
		for _, entry := range entries {
			var block map[string]json.RawMessage
			if json.Unmarshal(entry, &block) != nil || block == nil {
				unsupported["mcpToolCall.content.unknown"] = struct{}{}
				continue
			}
			kind, err := requiredString(block, "type")
			if err != nil {
				unsupported["mcpToolCall.content.unknown"] = struct{}{}
				continue
			}
			if kind != "text" {
				unsupported["mcpToolCall.content."+kind] = struct{}{}
				continue
			}
			text, err := requiredString(block, "text")
			if err != nil {
				return nil, nil, false, fmt.Errorf("mcpToolCall malformed: result text")
			}
			texts = append(texts, text)
		}
		if structured, ok := result["structuredContent"]; ok && !bytes.Equal(bytes.TrimSpace(structured), []byte("null")) {
			if !json.Valid(structured) {
				return nil, nil, false, fmt.Errorf("mcpToolCall malformed: structuredContent")
			}
			texts = append(texts, "structuredContent="+string(structured))
		}
	}
	if raw, ok := item["error"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		var failure map[string]json.RawMessage
		if json.Unmarshal(raw, &failure) != nil || failure == nil {
			return nil, nil, false, fmt.Errorf("mcpToolCall malformed: error")
		}
		message, err := requiredString(failure, "message")
		if err != nil {
			return nil, nil, false, fmt.Errorf("mcpToolCall malformed: error.message")
		}
		texts = append(texts, "error="+message)
		isError = true
	}
	return texts, unsupported, isError, nil
}
