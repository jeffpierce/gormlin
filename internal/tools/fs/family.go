package fs

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/diag"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	FamilyName  = "fs"
	CodeUnknown = "ERR-TOOL-UNKNOWN"
	CodeDenied  = "ERR-TOOL-DENIED"
	CodePath    = "ERR-TOOL-PATH"
	CodeBinary  = "ERR-TOOL-BINARY"
)

// Error is the filesystem family's typed error. Cause is retained for callers
// that need errors.Is/errors.As while Error() stays suitable for ToolResult text.
type Error struct {
	Code    string
	Action  string
	Message string
	Cause   error
}

// ToolError is an explicit compatibility name for callers that prefer the
// contract's terminology.
type ToolError = Error

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	message, _ := diag.RedactText(e.Message)
	if e.Cause != nil {
		cause, _ := diag.RedactText(e.Cause.Error())
		if cause != "" && !strings.Contains(message, cause) {
			message += ": " + cause
		}
	}
	if e.Action != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.Action, message)
	}
	return fmt.Sprintf("%s: %s", e.Code, message)
}

func (e *Error) Unwrap() error { return e.Cause }

func newToolError(code, message string, cause error) *Error {
	return &Error{Code: code, Message: message, Cause: cause}
}

// FamilyDefinition is the single advertised definition for the consolidated
// fs family. Anthropic rejects action-branch combinators in this input_schema,
// so the flat object advertises every field and the action handlers enforce
// the action-specific required and forbidden parameters.
func FamilyDefinition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        FamilyName,
		Description: fsDescription,
		InputSchema: []byte(fsSchema),
	}
}

const fsDescription = "Filesystem actions; relative paths use the workspace root. " +
	"read: path; offset (default 0) and limit (default 2000) count lines; hash is SHA-256 hex of the whole file's bytes. Text files up to 10 MiB, and the text of PDF files (optional pages such as 3 or 2-5; scanned PDFs without a text layer are refused). " +
	"write: path, content; default replaces or creates, overwrite:false creates only and refuses an existing file. append:true appends or creates; append cannot combine with hash or overwrite. hash guards replacement of existing content. Write content is UTF-8. Missing parents are created. " +
	"edit: path, required current SHA-256 hash from read/write, edits[] of search and optional replace (omission deletes). Edits run in order; each search must match exactly once. A missing or repeated search reports its edit number and writes nothing; the file is written once after all matches succeed. UTF-16 BOM and byte order are preserved by edit. Content replacement follows symlinks and replaces only the named hard-link entry. Hash guards serialize fs mutations in this process and recheck before publication, but are not a compare-and-swap against external programs. " +
	"list: required glob pattern, optional directory (default workspace root), limit (default 100); traverses subdirectories, basename patterns match at any depth, and {a,b} expands comma-separated alternatives. Supports * and ? within one path segment and ** across subdirectories; sorts newest first and has no cursor. Use a narrower pattern or higher limit for more results. " +
	"search: required case-sensitive regular-expression pattern, optional directory, file-filter glob, limit (default 50 matches). " +
	"delete: path; directories require recursive:true. move: source, destination; copy and overwrite default false. List/search results include examined, complete, and omitted counts; ignored counts gitignored entries (a skipped directory counts once, not its unseen descendants). No directory names are implicitly excluded. Gitignored files are skipped by default; a list/search that skipped any says so (ignored_matches, notice), and include_ignored:true includes them. A search that hits its time (60 s) or size budget returns its partial matches with complete:false and a stopped reason."

const fsSchema = `{
  "type":"object","additionalProperties":false,"required":["action"],
  "properties":{
    "action":{"type":"string","enum":["read","write","edit","list","search","delete","move"],"description":"Choose one action; only its own parameters are accepted."},
    "path":{"type":"string","description":"Required for read, write, edit, delete; relative to workspace root."},
    "offset":{"type":"number","description":"Read only: zero-based starting line; default 0."},
    "pages":{"type":"string","description":"Read only, PDF files: 1-based page or range such as 3 or 2-5; default all pages."},
    "limit":{"type":"number","description":"Read lines default 2000; list files default 100; search matches default 50. Nonpositive means no result cap."},
    "content":{"type":"string","description":"Write only: replacement or appended text; defaults to empty string."},
    "append":{"type":"boolean","description":"Write only: append or create; default false; cannot combine with hash or overwrite."},
    "hash":{"type":"string","description":"Current whole-file SHA-256 hex from read/write. Required for edit; write optionally checks it before replacement. Not used with append or overwrite:false."},
    "edits":{"type":"array","description":"Edit only: ordered exact-text replacements. Missing: edit N: the search string was not found in the file: <preview>. Repeated: edit N: the search string must match exactly once (matched K times). Either failure writes nothing.","items":{"type":"object","additionalProperties":false,"required":["search"],"properties":{"search":{"type":"string","description":"Nonempty exact text to replace, matching once."},"replace":{"type":"string","description":"Replacement text; omitted means empty text (delete the match)."}}}},
    "pattern":{"type":"string","description":"Required for list (file glob) and search (regular expression)."},
    "directory":{"type":"string","description":"List/search only: root directory; defaults to workspace root."},
    "glob":{"type":"string","description":"Search only: optional glob filtering file paths; a basename pattern matches at any depth."},
    "source":{"type":"string","description":"Move only: required source path."},
    "destination":{"type":"string","description":"Move only: required destination path."},
    "copy":{"type":"boolean","description":"Move only: copy instead of move; default false."},
    "overwrite":{"type":"boolean","description":"Write: default true; false refuses existing file. Move: default false; true replaces existing destination."},
    "include_ignored":{"type":"boolean","description":"List/search only: also traverse gitignored files and directories; default false."},
    "recursive":{"type":"boolean","description":"Delete only: required true to remove a directory; default false."}
  }
}`

// Dispatch decodes one family call after Registry.Run has made the shared
// tier decision, then delegates to the sibling action functions.
func Dispatch(ctx context.Context, _ tools.Policy, raw json.RawMessage) (tools.ToolResult, error) {
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil || params == nil {
		if err == nil {
			err = fmt.Errorf("arguments must be a JSON object")
		}
		return tools.ToolResult{}, newToolError(CodeUnknown, "fs arguments are invalid", err)
	}

	action, ok := params["action"].(string)
	if !ok || action == "" {
		return tools.ToolResult{}, newToolError(CodeUnknown, "fs action is required", nil)
	}
	if err := validateActionParams(action, params); err != nil {
		return tools.ToolResult{}, err
	}

	if !knownAction(action) {
		return tools.ToolResult{}, newToolError(CodeUnknown, fmt.Sprintf("unknown fs action %q", action), nil)
	}

	delete(params, "action")
	slog.DebugContext(ctx, "fs action dispatch", "module", fsModule, "family", FamilyName, "action", action)
	var result tools.ToolResult
	var err error
	switch action {
	case "read":
		result, err = Read(ctx, params)
	case "write":
		result, err = Write(ctx, params)
	case "edit":
		result, err = Edit(ctx, params)
	case "list":
		result, err = List(ctx, params)
	case "search":
		result, err = Search(ctx, params)
	case "delete":
		result, err = Delete(ctx, params)
	case "move":
		result, err = Move(ctx, params)
	}
	if err != nil {
		return tools.ToolResult{}, err
	}
	return result, nil
}

func knownAction(action string) bool {
	switch action {
	case "read", "write", "edit", "list", "search", "delete", "move":
		return true
	default:
		return false
	}
}

func stringParam(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return value
}

func requireString(params map[string]any, key string) (string, error) {
	value := stringParam(params, key)
	if value == "" {
		return "", newToolError(CodePath, fmt.Sprintf("%s is required", key), nil)
	}
	return value, nil
}

func optionalBool(params map[string]any, key string, fallback bool) (bool, error) {
	value, ok := params[key]
	if !ok {
		return fallback, nil
	}
	boolean, ok := value.(bool)
	if !ok {
		return false, newToolError(CodePath, fmt.Sprintf("%s must be a boolean", key), nil)
	}
	return boolean, nil
}

func jsonResult(value any) (tools.ToolResult, error) {
	return tools.JSONResult(value)
}
