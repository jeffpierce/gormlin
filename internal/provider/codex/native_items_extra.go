package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Codex-native actions beyond shell commands and MCP calls. Threads run with
// full access, so file edits, searches and image views must be visible and
// recorded, never silently dropped (docs/codex-recovery-next-slice-2026-09-17).
const (
	itemTypeFileChange      = "fileChange"
	itemTypeWebSearch       = "webSearch"
	itemTypeImageView       = "imageView"
	itemTypeImageGeneration = "imageGeneration"
	itemTypeCollabAgent     = "collabAgentToolCall"
	itemTypeSleep           = "sleep"

	maxPatchDiffBytes  = 16 << 10
	maxPatchTotalBytes = 64 << 10
)

func extraNativeKind(kind string) bool {
	switch kind {
	case itemTypeFileChange, itemTypeWebSearch, itemTypeImageView, itemTypeImageGeneration, itemTypeCollabAgent, itemTypeSleep:
		return true
	}
	return false
}

func extraNativeToolName(kind string, item map[string]json.RawMessage) string {
	switch kind {
	case itemTypeFileChange:
		return "native.apply_patch"
	case itemTypeWebSearch:
		return "native.web_search"
	case itemTypeImageView:
		return "native.view_image"
	case itemTypeImageGeneration:
		return "native.image_generation"
	case itemTypeSleep:
		return "native.sleep"
	}
	tool, _ := optionalString(item, "tool")
	if tool == "" {
		tool = "call"
	}
	return "native.agent." + tool
}

// projectExtraNative builds the canonical call (and, when completed, result)
// for one extra native item. Bulky payloads (generated image bytes, full
// search results) stay out of the transcript; diffs are bounded.
func projectExtraNative(item map[string]json.RawMessage, p nativeProjection, index int, completed bool) (nativeProjection, error) {
	status, err := optionalString(item, "status")
	if err != nil {
		return p, fmt.Errorf("%s malformed: status", p.kind)
	}
	if status == "" {
		status = "inProgress"
		if completed {
			status = "completed"
		}
	}
	p.status = status
	args, lines, err := extraNativeDetail(p.kind, item)
	if err != nil {
		return p, err
	}
	rawArgs, _ := json.Marshal(args)
	p.call = seam.ToolCall{ID: seam.OpaqueID(p.id), Name: extraNativeToolName(p.kind, item), Arguments: rawArgs, Index: index}
	if !completed {
		return p, nil
	}
	p.durationMS, p.durationInvalid = optionalDuration(item, "durationMs")
	lines = append(lines, "status="+status)
	p.result = seam.ToolResult{ToolCallID: seam.OpaqueID(p.id), Content: seam.TextContent(strings.Join(lines, "\n")),
		IsError: oneOf(status, "failed", "declined", "interrupted"), DurationMS: p.durationMS}
	return p, nil
}

func extraNativeDetail(kind string, item map[string]json.RawMessage) (map[string]any, []string, error) {
	switch kind {
	case itemTypeFileChange:
		return fileChangeDetail(item)
	case itemTypeWebSearch:
		query, err := optionalString(item, "query")
		if err != nil {
			return nil, nil, fmt.Errorf("webSearch malformed: query")
		}
		args := map[string]any{"query": query}
		if action, ok := item["action"]; ok && json.Valid(action) && !bytes.Equal(bytes.TrimSpace(action), []byte("null")) {
			args["action"] = json.RawMessage(action)
		}
		lines := []string{"query=" + query}
		var results []json.RawMessage
		if raw, ok := item["results"]; ok && json.Unmarshal(raw, &results) == nil && results != nil {
			lines = append(lines, "results="+strconv.Itoa(len(results)))
		}
		return args, lines, nil
	case itemTypeImageView:
		path, err := requiredString(item, "path")
		if err != nil {
			return nil, nil, fmt.Errorf("imageView malformed: path")
		}
		return map[string]any{"path": path}, []string{"viewed image " + path}, nil
	case itemTypeImageGeneration:
		prompt, _ := optionalString(item, "revisedPrompt")
		saved, _ := optionalString(item, "savedPath")
		lines := []string{}
		if saved != "" {
			lines = append(lines, "saved_path="+saved)
		}
		if fileID, _ := optionalString(item, "fileId"); boundedFileID(fileID) != "" {
			lines = append(lines, "file_id="+boundedFileID(fileID))
		}
		if raw, ok := item["failure"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) && json.Valid(raw) {
			lines = append(lines, "failure="+string(raw))
		}
		return map[string]any{"revised_prompt": prompt}, lines, nil
	case itemTypeSleep:
		duration, err := optionalInt64(item, "durationMs")
		if err != nil || duration == nil {
			return nil, nil, fmt.Errorf("sleep malformed: durationMs")
		}
		return map[string]any{"duration_ms": *duration}, nil, nil
	default:
		prompt, _ := optionalString(item, "prompt")
		model, _ := optionalString(item, "model")
		var receivers []string
		_ = json.Unmarshal(item["receiverThreadIds"], &receivers)
		args := map[string]any{"prompt": prompt, "model": model, "receiver_thread_ids": receivers}
		lines := []string{"agents=" + strconv.Itoa(len(receivers))}
		if raw, ok := item["agentsStates"]; ok && json.Valid(raw) && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			lines = append(lines, "agents_states="+string(raw))
		}
		return args, lines, nil
	}
}

func fileChangeDetail(item map[string]json.RawMessage) (map[string]any, []string, error) {
	var changes []struct {
		Path string `json:"path"`
		Diff string `json:"diff"`
		Kind struct {
			Type     string  `json:"type"`
			MovePath *string `json:"move_path"`
		} `json:"kind"`
	}
	if json.Unmarshal(item["changes"], &changes) != nil {
		return nil, nil, fmt.Errorf("fileChange malformed: changes")
	}
	summary := make([]map[string]any, 0, len(changes))
	lines := make([]string, 0, len(changes)*2)
	total := 0
	for _, change := range changes {
		entry := map[string]any{"path": change.Path, "kind": change.Kind.Type}
		header := change.Kind.Type + " " + change.Path
		if change.Kind.MovePath != nil && *change.Kind.MovePath != "" {
			entry["move_path"] = *change.Kind.MovePath
			header += " -> " + *change.Kind.MovePath
		}
		summary = append(summary, entry)
		lines = append(lines, header)
		diff := change.Diff
		if len(diff) > maxPatchDiffBytes {
			diff = truncateUTF8(diff, maxPatchDiffBytes) + "\n[diff truncated: " + strconv.Itoa(len(change.Diff)) + " bytes total]"
		}
		if total+len(diff) > maxPatchTotalBytes {
			lines = append(lines, "[diff omitted: patch output limit reached]")
			continue
		}
		total += len(diff)
		if diff != "" {
			lines = append(lines, diff)
		}
	}
	return map[string]any{"changes": summary}, lines, nil
}
