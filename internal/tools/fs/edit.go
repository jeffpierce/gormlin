package fs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	it "github.com/jeffpierce/gormlin/internal/tools"
)

// CodeHashMismatch is returned when a write or edit assertion is stale.
const CodeHashMismatch = "ERR-TOOL-HASH-MISMATCH"

type editOp struct{ search, replace string }

// Edit ports the read/guard/match/write path at
// C:/Users/jeffr/projects/gormlin-app/internal/agent/tools/file/file_edit.go:19-97.
// parseEdits below ports the source validator at file_edit.go:99-130. The
// action keeps the source's exactly-one-match rule and normalizes both the file
// and every edit string before matching, while adding the clean-room typed hash
// code.
func Edit(ctx context.Context, params map[string]interface{}) (it.ToolResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rawPath, err := requireString(params, "path")
	if err != nil {
		return it.ToolResult{}, err
	}
	expectedHash, err := requireString(params, "hash")
	if err != nil {
		return it.ToolResult{}, err
	}
	path, err := resolvePath(ctx, rawPath)
	if err != nil {
		return it.ToolResult{}, err
	}
	slog.Default().DebugContext(ctx, "fs edit starting", "module", fsModule, "action", "edit", "path", path)
	// Policy.Decide is consulted by the fs family dispatcher before this action
	// is called; no mutation occurs until after the guard and edit validation.

	edits, err := parseEdits(params)
	if err != nil {
		slog.Default().WarnContext(ctx, "fs edit rejected invalid edits", "module", fsModule, "action", "edit", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		slog.Default().WarnContext(ctx, "fs edit read failed", "module", fsModule, "action", "edit", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the file %q could not be read", rawPath), err)
	}
	actualHash := sha256Hex(data)
	if !strings.EqualFold(actualHash, expectedHash) {
		message := fmt.Sprintf("the file %q changed before fs.edit (expected hash %s, actual hash %s); re-read before editing", rawPath, expectedHash, actualHash)
		slog.Default().WarnContext(ctx, "fs edit hash mismatch", "module", fsModule, "action", "edit", "path", path, "expected_hash", expectedHash, "actual_hash", actualHash, "receipt", true)
		return it.ToolResult{}, newToolError(CodeHashMismatch, message, fmt.Errorf("expected hash %s, actual hash %s", expectedHash, actualHash))
	}
	slog.Default().InfoContext(ctx, "fs edit hash guard passed", "module", fsModule, "action", "edit", "path", path, "hash", actualHash, "receipt", true)

	content := string(data)
	hasCRLF := strings.Contains(content, "\r\n")
	content = normalizeCRLF(content)
	for index, edit := range edits {
		matches := strings.Count(content, edit.search)
		if matches == 0 {
			slog.Default().WarnContext(ctx, "fs edit search string not found", "module", fsModule, "action", "edit", "path", path, "edit_index", index+1, "matches", matches, "receipt", true)
			return it.ToolResult{}, fmt.Errorf("edit %d: the search string was not found in the file: %s", index+1, preview(edit.search))
		}
		if matches != 1 {
			slog.Default().WarnContext(ctx, "fs edit search string matched more than once", "module", fsModule, "action", "edit", "path", path, "edit_index", index+1, "matches", matches, "receipt", true)
			return it.ToolResult{}, fmt.Errorf("edit %d: the search string must match exactly once (matched %d times)", index+1, matches)
		}
		content = strings.Replace(content, edit.search, edit.replace, 1)
	}
	if hasCRLF {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		slog.Default().ErrorContext(ctx, "fs edit write failed", "module", fsModule, "action", "edit", "path", path, "error", err, "receipt", true)
		return it.ToolResult{}, newToolError(CodePath, fmt.Sprintf("the edited content could not be written to %q", rawPath), err)
	}
	finalHash := sha256Hex([]byte(content))
	totalLines := countLines(content)
	slog.Default().InfoContext(ctx, "fs edit completed", "module", fsModule, "action", "edit", "path", path, "edits_applied", len(edits), "total_lines", totalLines, "receipt", true)
	return jsonResult(map[string]interface{}{
		"path": rawPath, "hash": finalHash, "edits_applied": len(edits), "total_lines": totalLines,
	})
}

// parseEdits mirrors C:/Users/jeffr/projects/gormlin-app/internal/agent/tools/
// file/file_edit.go:99-130. CRLF is flattened before the exactly-one-match
// loop and before a replacement can be restored to disk.
func parseEdits(params map[string]interface{}) ([]editOp, error) {
	raw, ok := params["edits"]
	if !ok {
		return nil, fmt.Errorf("the \"edits\" parameter is required")
	}
	var items []interface{}
	switch value := raw.(type) {
	case []interface{}:
		items = value
	case []map[string]interface{}:
		items = make([]interface{}, len(value))
		for i := range value {
			items[i] = value[i]
		}
	default:
		return nil, fmt.Errorf("the \"edits\" parameter must be an array")
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("the \"edits\" array must contain at least one search/replace operation")
	}
	result := make([]editOp, 0, len(items))
	for index, item := range items {
		fields, ok := item.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("edit %d: expected an object with \"search\" and \"replace\" fields", index+1)
		}
		search, ok := fields["search"].(string)
		if !ok {
			return nil, fmt.Errorf("edit %d: \"search\" must be a non-empty string", index+1)
		}
		replace, ok := fields["replace"].(string)
		if !ok && fields["replace"] != nil {
			return nil, fmt.Errorf("edit %d: \"replace\" must be a string", index+1)
		}
		search = normalizeCRLF(search)
		replace = normalizeCRLF(replace)
		if search == "" {
			return nil, fmt.Errorf("edit %d: \"search\" must be a non-empty string", index+1)
		}
		result = append(result, editOp{search: search, replace: replace})
	}
	return result, nil
}

func preview(value string) string {
	if len(value) > 80 {
		return value[:80] + "..."
	}
	return value
}
