package tools

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
)

const (
	palaceCueMaxBytes   = 4096     // the whole cue, like the previous turn's query
	palaceCueMaxValue   = 64 << 10 // a longer argument is a payload, not an action
	palaceCueShortRunes = 160      // a one-line argument up to this is taken whole
	palaceCueMaxAnchors = 12       // per long argument
)

var (
	palaceCueURL    = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	palaceCueOpaque = regexp.MustCompile(`^[0-9a-fA-F-]{16,}$`)
	// palaceCueAnchor is what a long argument contributes besides its first
	// line: hosts, files and paths, commands, PR numbers, error codes, memory
	// and agent ids, model ids.
	palaceCueAnchor = regexp.MustCompile(strings.Join([]string{
		`https?://[^\s"'<>)\]]+`,
		`[\w./\\:~-]*[\w-]+\.(?:go|rs|tsx?|jsx?|py|cs|sql|sh|ps1|toml|toon|json|ya?ml|md|exe)\b`,
		`\b(?:go (?:build|test|vet|run)|npm (?:run|test|ci|install)|npx|gh (?:pr|run|issue|api)|git (?:push|merge|rebase|stash|switch|checkout|reset|fetch|commit|add|worktree))\b[^\n;|&` + "`" + `,]{0,40}`,
		`(?i:\b(?:PR|pull request|issue)\s+#?\d+\b)`,
		`#\d{1,7}\b`,
		`\b[A-Z][A-Z0-9]+(?:[-_][A-Z0-9]+)+\b`,
		`\b[a-z][a-z0-9_-]*:[a-z0-9][a-z0-9:_-]*\b`,
		`\b[a-z]+(?:-[a-z0-9.]+)*-\d[\w.-]*\b`,
	}, "|"))
)

// PalaceCue is the text the automatic Palace lookup searches with when an
// agent calls tools: each call's tool, action and argument anchors. It is ""
// when no call says anything about an action: one the host classes as a read
// (ActionClass), or a call to the Palace itself. Arguments the operator
// summary hides (sensitiveArgumentKey, diag.RedactOperatorSummary) and file
// contents, commands, argument vectors and MCP payloads stay out. The cue is
// never logged.
func PalaceCue(calls []ToolCall) string {
	seen := map[string]bool{}
	var lines []string
	for _, call := range calls {
		family, action, args := admissionPair(call)
		if strings.HasPrefix(family, "palace_") || ActionClass(family, action) == ActionRead ||
			family == "browser" && admissionResource(family, action, args, nil).Kind == "read_batch" {
			continue
		}
		// It opens with a word, not the tool's name: the whiff's prompt gate
		// declines text that starts like a shell command ("exec ...").
		line := "Using " + family + " " + action
		var parts []string
		if family == "exec" {
			if background, _ := args["background"].(bool); background {
				line += " in the background"
			} else {
				line += " in the foreground"
			}
			// A script can put a credential anywhere, even in its first word.
			parts = palaceCueText(stringValue(args, "workdir"))
		} else if family == "mcp" {
			// Third-party argument names and server configuration are opaque.
			for _, key := range []string{"server_name", "server", "tool"} {
				parts = append(parts, palaceCueText(stringValue(args, key))...)
			}
		} else {
			parts = palaceCueArguments(family, args)
		}
		for _, part := range parts {
			if !seen[part] {
				seen[part] = true
				line += "; " + part
			}
		}
		lines = append(lines, line)
	}
	return cutAtSpace(strings.Join(lines, "\n"), palaceCueMaxBytes)
}

// palaceCueArguments reads one argument object: its own values before the
// nested ones, so a long task list never crowds out the title above it.
func palaceCueArguments(family string, args map[string]any) []string {
	// Browser batches recurse through this function once per action.
	if family == "browser" && stringValue(args, "action") == "webmcp_call" {
		return palaceCueText(stringValue(args, "tool"))
	}
	keys := make([]string, 0, len(args))
	for key := range args {
		// fs move names a path "source"; everywhere else that is page source.
		hidden := sensitiveArgumentKey(key) && !(family == "fs" && key == "source")
		// "value" is what goes into a form field, like type_text's "text".
		if key != "action" && key != "value" && !hidden && !(family == "fs" && key == "edits") && !routingID(key) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var own, nested []string
	for _, key := range keys {
		if palaceCueArgv(key, args[key]) {
			continue
		}
		switch value := args[key].(type) {
		case string:
			own = append(own, palaceCueText(value)...)
		case float64:
			lower := strings.ToLower(key)
			if lower == "pr" || strings.Contains(lower, "pull") || strings.Contains(lower, "issue") {
				own = append(own, "#"+strconv.FormatInt(int64(value), 10))
			}
		case map[string]any:
			nested = append(nested, palaceCueArguments(family, value)...)
		case []any:
			for _, item := range value {
				switch item := item.(type) {
				case string:
					nested = append(nested, palaceCueText(item)...)
				case map[string]any:
					nested = append(nested, palaceCueArguments(family, item)...)
				}
			}
		}
	}
	return append(own, nested...)
}

// palaceCueArgv reports a program's argument vector. Any entry may be a secret
// and nothing in the entry says so: the flag that names it is the entry before
// ("--token", "value"), or there is none. So the whole vector stays out. An
// object under the same name has named fields and is
// read like any other.
func palaceCueArgv(key string, value any) bool {
	if _, object := value.(map[string]any); object {
		return false
	}
	key = strings.ToLower(key)
	for _, suffix := range []string{"args", "argv", "arguments"} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	items, _ := value.([]any)
	for _, item := range items {
		// A flag, not a "- " list item.
		if text, _ := item.(string); len(text) > 1 && text[0] == '-' && text[1] != ' ' {
			return true
		}
	}
	return len(items) > 0 && (key == "command" || key == "cmd")
}

// routingID reports a handle (tab_id, job_id, account_id): it names no topic.
// Agent and model ids do.
func routingID(key string) bool {
	return strings.HasSuffix(key, "_id") && !strings.Contains(key, "agent") && !strings.Contains(key, "model")
}

// palaceCueText is what one argument says: a short single line whole, of
// anything longer the first line and the anchors.
func palaceCueText(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > palaceCueMaxValue || palaceCueOpaque.MatchString(value) ||
		strings.HasPrefix(strings.ToLower(value), "data:") {
		return nil
	}
	safe, _ := diag.RedactOperatorSummary(strings.ToValidUTF8(value, " "))
	safe = strings.ReplaceAll(safe, "<redacted>", " ")
	safe = palaceCueURL.ReplaceAllStringFunc(safe, func(url string) string {
		if at := strings.IndexAny(url, "?#"); at >= 0 {
			return url[:at]
		}
		return url
	})
	safe = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return ' '
		}
		return r
	}, safe))
	first, rest, long := strings.Cut(safe, "\n")
	if utf8.RuneCountInString(first) > palaceCueShortRunes {
		first, rest, long = cutAtSpace(first, palaceCueShortRunes), safe, true
	}
	var parts []string
	if first = strings.TrimSpace(first); first != "" {
		parts = append(parts, first)
	}
	if long {
		for _, anchor := range palaceCueAnchor.FindAllString(rest, palaceCueMaxAnchors) {
			parts = append(parts, strings.TrimSpace(anchor))
		}
	}
	return parts
}

// cutAtSpace bounds text to limit bytes, ending on a whole word.
func cutAtSpace(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	if at := strings.LastIndexAny(text[:limit], " \n"); at > 0 {
		return text[:at]
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}
