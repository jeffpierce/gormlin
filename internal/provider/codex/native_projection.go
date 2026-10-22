package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nativeProjection is the qualified provider observation used by stream.go.
// It contains only canonical tool parts; the provider item never escapes in
// ContentBlock.Data or in a diagnostic log.
type nativeProjection struct {
	kind              string
	id                string
	call              seam.ToolCall
	result            seam.ToolResult
	status            string
	durationMS        *int64
	durationInvalid   bool
	exitCode          *int64
	exitContradiction bool
	outputState       string
	outputBytes       int
	unsupportedKinds  []string
}

func nativeKind(raw string) (string, bool) {
	switch raw {
	case itemTypeCommandExecution, legacyCommandExecution:
		return itemTypeCommandExecution, true
	case itemTypeMCPToolCall, legacyMCPToolCall:
		return itemTypeMCPToolCall, true
	default:
		return raw, extraNativeKind(raw)
	}
}

func nativeIdentity(raw json.RawMessage) (kind, id string, ok bool) {
	var item map[string]json.RawMessage
	if json.Unmarshal(raw, &item) != nil || item == nil {
		return "", "", false
	}
	rawKind, err := requiredString(item, "type")
	if err != nil {
		return "", "", false
	}
	id, err = requiredString(item, "id")
	if err != nil || id == "" {
		return "", "", false
	}
	kind, ok = nativeKind(rawKind)
	if !ok {
		if isKnownNonToolItem(rawKind) {
			return rawKind, id, true
		}
		return unsupportedKind(rawKind), id, true
	}
	return kind, id, true
}

func projectNativeItem(raw json.RawMessage, index int, completed bool) (nativeProjection, bool, error) {
	item, kind, id, err := nativeItem(raw)
	if err != nil {
		return nativeProjection{}, false, err
	}
	if extraNativeKind(kind) {
		p, err := projectExtraNative(item, nativeProjection{kind: kind, id: id}, index, completed)
		return p, err == nil, err
	}
	if kind != itemTypeCommandExecution && kind != itemTypeMCPToolCall {
		return nativeProjection{kind: kind, id: id}, false, nil
	}
	status, err := requiredString(item, "status")
	if err != nil {
		return nativeProjection{}, false, fmt.Errorf("%s malformed: status", kind)
	}
	if (kind == itemTypeCommandExecution && !oneOf(status, "inProgress", "completed", "failed", "declined")) ||
		(kind == itemTypeMCPToolCall && !oneOf(status, "inProgress", "completed", "failed")) {
		return nativeProjection{}, false, fmt.Errorf("%s malformed: status", kind)
	}
	if completed && status == "inProgress" {
		return nativeProjection{}, false, fmt.Errorf("%s completed with inProgress status", kind)
	}

	p := nativeProjection{kind: kind, id: id, status: status}
	switch kind {
	case itemTypeCommandExecution:
		p, err = projectNativeCommand(item, p, index, completed)
	case itemTypeMCPToolCall:
		p, err = projectNativeMCP(item, p, index, completed)
	}
	if err != nil {
		return nativeProjection{}, false, err
	}
	return p, true, nil
}

func nativeItem(raw json.RawMessage) (map[string]json.RawMessage, string, string, error) {
	var item map[string]json.RawMessage
	if json.Unmarshal(raw, &item) != nil || item == nil {
		return nil, "", "", fmt.Errorf("item is not an object")
	}
	rawKind, err := requiredString(item, "type")
	if err != nil || rawKind == "" {
		return nil, "", "", fmt.Errorf("item type is missing")
	}
	id, err := requiredString(item, "id")
	if err != nil || id == "" {
		return nil, "", "", fmt.Errorf("item id is missing")
	}
	kind, ok := nativeKind(rawKind)
	if !ok {
		if isKnownNonToolItem(rawKind) {
			kind = rawKind
		} else {
			kind = unsupportedKind(rawKind)
		}
	}
	return item, kind, id, nil
}

func projectNativeCommand(item map[string]json.RawMessage, p nativeProjection, index int, completed bool) (nativeProjection, error) {
	command, err := requiredString(item, "command")
	if err != nil {
		return p, fmt.Errorf("commandExecution malformed: command")
	}
	cwd, err := requiredString(item, "cwd")
	if err != nil {
		return p, fmt.Errorf("commandExecution malformed: cwd")
	}
	args, _ := json.Marshal(map[string]string{"command": command, "cwd": cwd})
	p.call = seam.ToolCall{ID: seam.OpaqueID(p.id), Name: "native.command_execution", Arguments: args, Index: index}
	if !completed {
		return p, nil
	}
	output, outputState, outputBytes, err := observedAggregatedOutput(item)
	if err != nil {
		return p, fmt.Errorf("commandExecution malformed: aggregatedOutput")
	}
	p.outputState, p.outputBytes = outputState, outputBytes
	p.exitCode, err = optionalInt64(item, "exitCode")
	if err != nil {
		return p, fmt.Errorf("commandExecution malformed: exitCode")
	}
	p.durationMS, p.durationInvalid = optionalDuration(item, "durationMs")
	text := []string{}
	switch outputState {
	case "unavailable":
		text = append(text, "output unavailable from provider")
	case "present_empty":
		text = append(text, "output=")
	default:
		text = append(text, output)
	}
	text = append(text, "status="+p.status)
	if p.exitCode != nil {
		text = append(text, "exitCode="+strconv.FormatInt(*p.exitCode, 10))
	}
	p.result = seam.ToolResult{
		ToolCallID: seam.OpaqueID(p.id), Content: seam.TextContent(strings.Join(text, "\n")),
		IsError: (p.status == "failed" || p.status == "declined" || (p.exitCode != nil && *p.exitCode != 0)), DurationMS: p.durationMS,
	}
	p.exitContradiction = p.status == "completed" && p.exitCode != nil && *p.exitCode != 0
	return p, nil
}

func observedAggregatedOutput(item map[string]json.RawMessage) (string, string, int, error) {
	raw, ok := item["aggregatedOutput"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", "unavailable", 0, nil
	}
	var output string
	if json.Unmarshal(raw, &output) != nil {
		return "", "", 0, fmt.Errorf("aggregatedOutput is not a string")
	}
	if output == "" {
		return "", "present_empty", 0, nil
	}
	return output, "present", len(output), nil
}

func projectNativeMCP(item map[string]json.RawMessage, p nativeProjection, index int, completed bool) (nativeProjection, error) {
	server, err := requiredString(item, "server")
	if err != nil {
		return p, fmt.Errorf("mcpToolCall malformed: server")
	}
	tool, err := requiredString(item, "tool")
	if err != nil {
		return p, fmt.Errorf("mcpToolCall malformed: tool")
	}
	args, ok := item["arguments"]
	if !ok || !json.Valid(args) {
		return p, fmt.Errorf("mcpToolCall malformed: arguments")
	}
	p.call = seam.ToolCall{ID: seam.OpaqueID(p.id), Name: "native.mcp." + server + "." + tool,
		Arguments: append(json.RawMessage(nil), args...), Index: index}
	if !completed {
		return p, nil
	}
	texts, unsupported, providerError, err := mcpResultText(item, p.status)
	if err != nil {
		return p, err
	}
	if len(unsupported) > 0 {
		p.unsupportedKinds = append(p.unsupportedKinds, "unsupported_content")
	}
	sort.Strings(p.unsupportedKinds)
	if len(texts) == 0 {
		texts = append(texts, "status="+p.status)
	} else {
		texts = append(texts, "status="+p.status)
	}
	p.durationMS, p.durationInvalid = optionalDuration(item, "durationMs")
	p.result = seam.ToolResult{ToolCallID: seam.OpaqueID(p.id), Content: seam.TextContent(strings.Join(texts, "\n")),
		IsError: providerError || p.status == "failed", DurationMS: p.durationMS}
	return p, nil
}

func optionalInt64(item map[string]json.RawMessage, name string) (*int64, error) {
	raw, ok := item[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var number json.Number
	if json.Unmarshal(raw, &number) != nil {
		return nil, fmt.Errorf("%s is not an integer", name)
	}
	value, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%s is not an integer", name)
	}
	return &value, nil
}

func optionalDuration(item map[string]json.RawMessage, name string) (*int64, bool) {
	value, err := optionalInt64(item, name)
	if err != nil || (value != nil && *value < 0) {
		return nil, true
	}
	return value, false
}
