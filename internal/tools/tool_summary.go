package tools

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxToolTargetRunes = 200

// ToolSummary is the safe, bounded operator-facing description of one call.
type ToolSummary struct {
	Action string
	Target string
}

// SummarizeToolCall is the single family-aware description used by transcript
// rows, retained-frame projection, and completion receipts. It reads only
// action and target fields; request bodies and file contents never qualify.
func SummarizeToolCall(name string, raw json.RawMessage) ToolSummary {
	args := decodeToolArguments(raw)
	action, target := familySummary(name, args)
	if name == "exec" {
		var command string
		if json.Unmarshal(raw, &command) == nil && command != "" {
			action, target = "run", command
		}
	}
	if action == "" {
		action = stringValue(args, "action")
	}
	if action == "" {
		action = "call"
	}
	if target == "" {
		target = firstSafeArgument(raw, args)
	}
	if target == "" {
		if len(raw) > 0 {
			target = "arguments provided"
		} else {
			target = "no arguments"
		}
	}
	action = safeSummaryPart(action, 64)
	target = safeSummaryPart(target, maxToolTargetRunes)
	return ToolSummary{Action: action, Target: target}
}

// AddToolSummaries enriches stored canonical calls when a transcript is
// projected. Existing rows are computed from their retained arguments here.
func AddToolSummaries(content *seam.Content) {
	if content == nil {
		return
	}
	for i := range content.Blocks {
		call := content.Blocks[i].ToolCall
		if content.Blocks[i].Type != seam.ContentBlockToolUse || call == nil {
			continue
		}
		if call.Action != "" && call.Target != "" {
			continue
		}
		summary := SummarizeToolCall(call.Name, call.Arguments)
		call.Action, call.Target = summary.Action, summary.Target
	}
}

func decodeToolArguments(raw json.RawMessage) map[string]any {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil || args == nil {
		return map[string]any{}
	}
	return args
}

func familySummary(name string, args map[string]any) (string, string) {
	switch name {
	case "fs":
		return summarizeFS(args)
	case "exec":
		return summarizeExec(args)
	case "browser":
		return summarizeBrowser(args)
	case "palace":
		return summarizePalace(args)
	case "mcp":
		return summarizeMCP(args)
	case "web_search":
		return "search", quoteArgument(stringValue(args, "query"))
	default:
		return stringValue(args, "action"), ""
	}
}

func summarizeFS(args map[string]any) (string, string) {
	action := stringValue(args, "action")
	switch action {
	case "search":
		pattern := stringValue(args, "pattern")
		// Retained calls from before the path rename still use directory.
		directory := firstNonEmpty(stringValue(args, "path"), stringValue(args, "directory"))
		if pattern != "" && directory != "" {
			return action, strconv.Quote(pattern) + " in " + directory
		}
		if pattern != "" {
			return action, strconv.Quote(pattern)
		}
		return action, firstNonEmpty(directory, "search target unavailable")
	case "move":
		from, to := stringValue(args, "source"), stringValue(args, "destination")
		if from != "" && to != "" {
			return action, from + " → " + to
		}
		return action, firstNonEmpty(from, to)
	default:
		return action, firstNonEmpty(stringValue(args, "path"), stringValue(args, "directory"))
	}
}

func summarizeExec(args map[string]any) (string, string) { return "run", commandLine(args) }

func summarizeBrowser(args map[string]any) (string, string) {
	target := firstNonEmpty(stringValue(args, "url"), stringValue(args, "selector"), stringValue(args, "target"))
	if strings.HasPrefix(strings.ToLower(target), "data:") {
		target = "data URL (content omitted)"
	}
	action := stringValue(args, "action")
	if strings.HasPrefix(action, "webmcp_") {
		target = stringValue(args, "tool")
	}
	if steps, ok := args["actions"].([]any); ok && action == "batch" {
		target = strconv.Itoa(len(steps)) + " steps"
	}
	return action, target
}

func summarizePalace(args map[string]any) (string, string) {
	request, _ := args["request"].(map[string]any)
	action := firstNonEmpty(stringValue(request, "action"), stringValue(args, "action"), stringValue(args, "area"))
	target := firstNonEmpty(stringValue(request, "memory_id"), stringValue(request, "reference"), stringValue(request, "ref"),
		stringValue(request, "database"), stringValue(request, "id"), stringValue(args, "database"))
	return action, target
}

func summarizeMCP(args map[string]any) (string, string) {
	action := firstNonEmpty(stringValue(args, "action"), "call")
	server := firstNonEmpty(stringValue(args, "server"), stringValue(args, "server_name"))
	tool := firstNonEmpty(stringValue(args, "tool"), stringValue(args, "tool_name"))
	object := firstNonEmpty(stringValue(args, "resource"), stringValue(args, "uri"), stringValue(args, "path"),
		stringValue(args, "id"), stringValue(args, "name"))
	target := tool
	if server != "" && tool != "" {
		target = server + "/" + tool
	}
	if object != "" && object != target {
		target = strings.TrimSpace(target + " " + object)
	}
	return action, target
}

func commandLine(args map[string]any) string {
	command := firstNonEmpty(stringValue(args, "command"), stringValue(args, "script"), stringValue(args, "cmd"))
	if command == "" {
		return ""
	}
	values, _ := args["args"].([]any)
	parts := []string{command}
	for _, value := range values {
		if text, ok := value.(string); ok {
			parts = append(parts, quoteArgument(text))
		}
	}
	return strings.Join(parts, " ")
}

func quoteArgument(value string) string {
	if strings.ContainsAny(value, " \t\r\n\"'") {
		return strconv.Quote(value)
	}
	return value
}

func firstSafeArgument(raw json.RawMessage, args map[string]any) string {
	var scalar string
	if json.Unmarshal(raw, &scalar) == nil && strings.TrimSpace(scalar) != "" {
		return quoteArgument(scalar)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err == nil && token == json.Delim('{') {
		for decoder.More() {
			keyValue, err := decoder.Token()
			if err != nil {
				break
			}
			key, _ := keyValue.(string)
			var value json.RawMessage
			if decoder.Decode(&value) != nil || sensitiveArgumentKey(key) || strings.EqualFold(key, "action") {
				continue
			}
			var text string
			if json.Unmarshal(value, &text) == nil && strings.TrimSpace(text) != "" {
				return key + "=" + quoteArgument(text)
			}
		}
	}
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if sensitiveArgumentKey(key) || strings.EqualFold(key, "action") {
			continue
		}
		if value, ok := args[key].(string); ok && strings.TrimSpace(value) != "" {
			return key + "=" + quoteArgument(value)
		}
	}
	return ""
}

func sensitiveArgumentKey(key string) bool {
	key = strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(key))
	for _, word := range []string{"authorization", "credential", "password", "secret", "token", "cookie", "apikey", "privatekey", "body", "content", "payload", "data", "transcript", "conversation", "history", "message", "prompt", "page", "html", "dom", "source", "script", "code", "document", "markup", "image", "audio", "video", "binary", "blob", "bytes", "buffer", "filedata", "filecontent", "base64"} {
		if strings.Contains(key, word) {
			return true
		}
	}
	return key == "auth" || key == "key" || key == "text"
}

func safeSummaryPart(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	value, _ = diag.RedactOperatorSummary(value)
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit-1]) + "…"
}
