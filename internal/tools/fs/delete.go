package fs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// Delete is the filesystem delete action. A directory is never removed unless
// recursive:true is explicit. The source file_delete.go:13-59 removed an empty
// directory implicitly; this clean-room action keeps the safer explicit flag.
func Delete(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	rawPath, err := requireString(params, "path")
	if err != nil {
		return tools.ToolResult{}, err
	}
	path, err := resolvePath(ctx, rawPath)
	if err != nil {
		return tools.ToolResult{}, err
	}
	recursive, err := optionalBool(params, "recursive", false)
	if err != nil {
		return tools.ToolResult{}, err
	}

	unlock, err := beginMutation(ctx, "delete")
	if err != nil {
		return tools.ToolResult{}, err
	}
	defer unlock()

	slog.DebugContext(ctx, "fs delete starting", "module", fsModule,
		"action", "delete", "path", path, "recursive", recursive)
	info, err := os.Stat(path)
	if err != nil {
		slog.InfoContext(ctx, "fs delete path unavailable", "module", fsModule, "receipt", true,
			"path", path, "error", err)
		return tools.ToolResult{}, newToolError(CodePath,
			fmt.Sprintf("the path %q could not be found or accessed", rawPath), err)
	}

	if info.IsDir() {
		if !recursive {
			slog.InfoContext(ctx, "fs delete directory refused", "module", fsModule, "receipt", true,
				"path", path, "reason", "recursive flag not set")
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the directory %q will not be deleted; pass recursive:true", rawPath), nil)
		}
		if removeErr := os.RemoveAll(path); removeErr != nil {
			slog.ErrorContext(ctx, "fs delete directory failed", "module", fsModule,
				"path", path, "error", removeErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the directory %q could not be deleted", rawPath), removeErr)
		}
		slog.InfoContext(ctx, "fs delete directory completed", "module", fsModule,
			"path", path, "recursive", true)
		return jsonResult(map[string]any{
			"path":      rawPath,
			"deleted":   true,
			"type":      "directory",
			"recursive": true,
		})
	}

	if removeErr := os.Remove(path); removeErr != nil {
		slog.ErrorContext(ctx, "fs delete file failed", "module", fsModule,
			"path", path, "error", removeErr)
		return tools.ToolResult{}, newToolError(CodePath,
			fmt.Sprintf("the file %q could not be deleted", rawPath), removeErr)
	}
	slog.InfoContext(ctx, "fs delete file completed", "module", fsModule, "path", path)
	return jsonResult(map[string]any{
		"path":    rawPath,
		"deleted": true,
		"type":    "file",
	})
}

// resolvePath is shared by mutation actions and makes workspace-root authority
// explicit. RootFromContext is the workspace-root sibling seam; its stand-in is
// named and temporary until that sibling is joined.
func resolvePath(ctx context.Context, raw string) (string, error) {
	root := workspace.RootFromContext(ctx)
	if root.Path == "" {
		return "", newToolError(CodePath, "workspace root is unavailable", nil)
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw), nil
	}
	return filepath.Clean(filepath.Join(root.Path, raw)), nil
}
