package actionlog

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// presentedResult gives the agent one short readable rendering. The same
// redacted fields remain as structured Data in the retained canonical block.
// Provider adapters send Text, so the JSON is not copied into the model prompt.
func presentedResult(text string, value any) (tools.ToolResult, error) {
	encoded, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return tools.ToolResult{Content: text, Blocks: []tools.Block{{
		Type: tools.BlockTypeJSON, Text: text, Data: []byte(encoded),
	}}}, nil
}

func humanTime(raw string) string {
	when, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return "time not retained"
	}
	return when.Local().Format("3:04 PM")
}

func cleanLabel(raw string) string {
	return strings.ReplaceAll(strings.TrimSpace(raw), "_", " ")
}

func humanAction(a action) string {
	var args map[string]any
	_ = json.Unmarshal([]byte(a.ArgumentsSummary), &args)
	field := func(key string) string { value, _ := args[key].(string); return value }
	verb := cleanLabel(field("action"))
	target := field("path")
	if target == "" {
		target = field("directory")
	}
	if target == "" {
		target = field("url")
	}
	if target == "" {
		target = field("query")
	}
	switch a.Tool {
	case "fs":
		if verb == "" {
			verb = "File action"
		} else {
			verb = strings.ToUpper(verb[:1]) + verb[1:]
		}
	case "browser":
		if verb == "" {
			verb = "Browser action"
		} else {
			verb = "Browser " + verb
		}
	case "exec":
		verb = "Run command"
		target = field("script")
		if target == "" {
			target = field("command")
		}
		if target == "" {
			target = field("cmd")
		}
	case "web_search":
		verb = "Search web"
	case "web_fetch":
		verb = "Fetch page"
	case "recent_actions":
		verb = "Read recent actions"
	case "clock":
		verb = "Read clock"
	case "ask_user":
		verb = "Ask user"
	default:
		verb = cleanLabel(a.Tool)
		if action := cleanLabel(field("action")); action != "" {
			verb += " " + action
		}
	}
	if target != "" {
		return verb + " · " + summarize(target, 100)
	}
	return verb
}

func humanState(a action) string {
	switch a.ResultState {
	case "completed":
		return "completed"
	case "error":
		return "failed"
	default:
		if a.Observation == "provider_requested_only" {
			return "no completion retained; execution not observed"
		}
		return "no completion retained"
	}
}

func readableSummary(raw string) string {
	if raw == "" {
		return ""
	}
	var data map[string]any
	if json.Unmarshal([]byte(raw), &data) == nil {
		for _, key := range []string{"message", "summary", "outcome", "status", "stdout", "path"} {
			if value, ok := data[key].(string); ok && value != "" {
				return summarize(value, 100)
			}
		}
		return ""
	}
	return summarize(raw, 100)
}

func formatPage(p page) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Recent actions (%d shown; retained calls only):\n", len(p.Actions))
	if len(p.Actions) == 0 {
		b.WriteString("No retained tool calls in this conversation.\n")
	}
	for _, a := range p.Actions {
		fmt.Fprintf(&b, "• %s · %s · %s [detail %d]", humanTime(a.StartedAt), humanAction(a), humanState(a), a.StartSequence)
		if summary := readableSummary(a.ResultSummary); summary != "" {
			fmt.Fprintf(&b, " · %s", summary)
		}
		b.WriteByte('\n')
	}
	if p.NextSequence != nil {
		fmt.Fprintf(&b, "More: list with before_sequence %d.\n", *p.NextSequence)
	}
	b.WriteString("For arguments and result, use detail with start_sequence from a row.")
	return b.String()
}

func humanField(key string) string {
	label := cleanLabel(key)
	if label == "" {
		return "Value"
	}
	return strings.ToUpper(label[:1]) + label[1:]
}

func fieldLines(b *strings.Builder, prefix string, value any, depth int) {
	if depth > 2 {
		b.WriteString(prefix + ": nested details retained\n")
		return
	}
	switch row := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(row))
		for key := range row {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			fieldLines(b, prefix+humanField(key), row[key], depth+1)
		}
	case []any:
		fmt.Fprintf(b, "%s: %d items\n", prefix, len(row))
	case string:
		fmt.Fprintf(b, "%s: %s\n", prefix, summarize(row, 1024))
	default:
		fmt.Fprintf(b, "%s: %v\n", prefix, row)
	}
}

func formatDetail(e detailEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nStarted: %s\nTurn: %s\nResult: %s\n", humanAction(e.action), humanTime(e.StartedAt), cleanLabel(e.TurnState), humanState(e.action))
	b.WriteString("Arguments:\n")
	fieldLines(&b, "  ", e.Arguments, 0)
	if e.ResultError != "" {
		fmt.Fprintf(&b, "Error: %s\n", e.ResultError)
	}
	for _, block := range e.Result {
		if block.Type == "image" {
			fmt.Fprintf(&b, "Image result: %s\n", block.MediaType)
			continue
		}
		var structured any
		if json.Unmarshal([]byte(block.Text), &structured) == nil {
			b.WriteString("Result details:\n")
			fieldLines(&b, "  ", structured, 0)
		} else if block.Text != "" {
			fmt.Fprintf(&b, "Output: %s\n", block.Text)
		}
	}
	if e.ResultTruncated {
		b.WriteString("Further result detail was omitted at the 8 KiB limit.\n")
	}
	if e.ResultState == "no_completion_retained" {
		b.WriteString("No completion was retained; no result was observed.\n")
	}
	return strings.TrimSpace(b.String())
}
