package fs

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	Code                               string
	Action                             string
	Message                            string
	Cause                              error
	Refused                            bool
	ReadPathClass, ReadRule, ReadCause string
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

func (e *Error) ToolFailureEvidence() *tools.Failure {
	if e == nil || !e.Refused {
		return nil
	}
	return &tools.Failure{Kind: tools.FailureRefused, Cause: seam.Cause{Code: seam.Code(tools.CodeToolTierDenied),
		Source: "tools.fs", Type: "tier_denied", Detail: e.Error()}, ReadPathClass: e.ReadPathClass,
		ReadRule: e.ReadRule, ReadCause: e.ReadCause}
}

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
	"read: path; offset (default 0) and limit (default 2000) count lines; returns hash, the SHA-256 of the whole file. Reads text files up to 10 MiB, the text of PDFs (optional pages such as 3 or 2-5; a scanned PDF with no text layer comes back as page images, up to 20 pages per read, with next_pages for the rest), and images (PNG, JPEG, GIF, WebP, BMP, TIFF, ICO, AVIF, HEIC), which come back as an image you can look at; other formats and oversized images are converted and scaled to fit, and the result says so. " +
	"A file the person put in the composer reads by the reference the host prints with it, attachment:<64-character lower-case hex digest>; that reference works in any folder or Project and reads only that file. For it offset and limit are bytes rather than lines: offset defaults to 0, limit defaults to 32768 bytes and is at most 65536, and the bytes are counted from the start of the file, so a file bigger than one page is read by moving offset forward. Text the attachment decodes as UTF-8 comes back as text; anything else comes back as base64 of those exact bytes, with the media type, file name and total size, and it is never turned into chat text. " +
	"write: path, content (UTF-8); replaces or creates, creating missing parents. overwrite:false only creates; append:true appends or creates and takes no hash or overwrite; hash, if given, must match the current file. " +
	"edit: path and edits[] of search and optional replace (omit to delete). Edits apply in order and each search must match exactly once; if one fails, nothing is written and the error names it. Edit keeps a UTF-16 BOM and byte order. Supply hash from a prior read or write to require matching file contents. This check is atomic for this process's fs calls. " +
	"list: glob pattern, optional path and limit (default 100); searches subdirectories, newest first. A basename pattern matches at any depth; * and ? stay within a path segment, ** crosses them, {a,b} expands. Narrow the pattern or raise limit for more. " +
	"search: case-sensitive regular expression pattern, optional path, glob file filter and limit (default 50 matches). " +
	"delete: path; a directory needs recursive:true. move: source, destination; copy and overwrite default false. " +
	"list and search skip gitignored files unless include_ignored:true and say when they skipped any; results report examined, complete and omitted counts. A search that hits its 60 s or size budget returns what it found with complete:false and the reason."

const fsSchema = `{
  "type":"object","additionalProperties":false,"required":["action"],
  "properties":{
    "action":{"type":"string","enum":["read","write","edit","list","search","delete","move"],"description":"Choose one action; only its own parameters are accepted."},
    "path":{"type":"string","description":"Required for read, write, edit, delete; optional root for list/search (defaults to workspace root). Relative paths start at the workspace root."},
    "offset":{"type":"number","description":"Read only: zero-based starting line; default 0."},
    "pages":{"type":"string","description":"Read only, PDF files: 1-based page or range such as 3 or 2-5; default all pages."},
    "limit":{"type":"number","description":"Read lines default 2000; list files default 100; search matches default 50. Nonpositive means no result cap."},
    "content":{"type":"string","description":"Write only: replacement or appended text; defaults to empty string."},
    "append":{"type":"boolean","description":"Write only: append or create; default false; cannot combine with hash or overwrite."},
    "hash":{"type":"string","description":"Optional SHA-256 check for edit or write, using the hash from read or write. Omit for append or overwrite:false."},
    "edits":{"type":"array","description":"Edit only: exact-text replacements applied in order; each search must match once, or nothing is written.","items":{"type":"object","additionalProperties":false,"required":["search"],"properties":{"search":{"type":"string","description":"Nonempty exact text to replace, matching once."},"replace":{"type":"string","description":"Replacement text; omitted means empty text (delete the match)."}}}},
    "pattern":{"type":"string","description":"Required for list (file glob) and search (regular expression)."},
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
