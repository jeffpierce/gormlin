package fs

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const fsModule = "tools.fs"

// Move is the filesystem move action. It follows the old file tool's ordering:
// validate both paths, preserve an existing destination unless overwrite is
// explicit, create the destination parent, then prefer rename over copying.
// The source implementation is C:/Users/jeffr/projects/gormlin-app/
// internal/agent/tools/file/file_move.go:15-119; its copy helper is :121-140.
func Move(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	rawSource, err := requireString(params, "source")
	if err != nil {
		return tools.ToolResult{}, err
	}
	rawDestination, err := requireString(params, "destination")
	if err != nil {
		return tools.ToolResult{}, err
	}
	source, err := resolvePath(ctx, rawSource)
	if err != nil {
		return tools.ToolResult{}, err
	}
	destination, err := resolvePath(ctx, rawDestination)
	if err != nil {
		return tools.ToolResult{}, err
	}
	copyMode, err := optionalBool(params, "copy", false)
	if err != nil {
		return tools.ToolResult{}, err
	}
	overwrite, err := optionalBool(params, "overwrite", false)
	if err != nil {
		return tools.ToolResult{}, err
	}

	slog.DebugContext(ctx, "fs move starting", "module", fsModule,
		"action", "move", "source", source, "destination", destination,
		"copy", copyMode, "overwrite", overwrite)

	// The old tool checked a destination's parent when the destination did not
	// exist (file_move.go:36-47). Workspace policy is centralized in family.go;
	// retain the same parent derivation here for the mkdir and diagnostic path.
	destinationCheck := destination
	if _, statErr := os.Stat(destination); os.IsNotExist(statErr) {
		if parent := filepath.Dir(destination); parent != "" {
			destinationCheck = parent
		}
	}
	if _, statErr := os.Stat(source); statErr != nil {
		slog.InfoContext(ctx, "fs move source unavailable", "module", fsModule, "receipt", true,
			"source", source, "destination_check", destinationCheck, "error", statErr)
		return tools.ToolResult{}, newToolError(CodePath,
			fmt.Sprintf("the source file %q could not be found or accessed", rawSource), statErr)
	}

	if _, statErr := os.Stat(destination); statErr == nil && !overwrite {
		slog.InfoContext(ctx, "fs move destination exists", "module", fsModule, "receipt", true,
			"destination", destination)
		return tools.ToolResult{}, newToolError(CodePath,
			fmt.Sprintf("the destination %q already exists; pass overwrite:true to replace it", rawDestination), nil)
	}

	if parent := filepath.Dir(destination); parent != "" {
		if mkErr := os.MkdirAll(parent, 0o755); mkErr != nil {
			slog.ErrorContext(ctx, "fs move destination parent failed", "module", fsModule,
				"destination", destination, "error", mkErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the destination directory for %q could not be created", rawDestination), mkErr)
		}
	}

	if copyMode {
		// Explicit copy mode intentionally does not attempt rename, so the
		// cross_filesystem field is omitted: no cross-device result was observed.
		if copyErr := copyFile(source, destination); copyErr != nil {
			slog.ErrorContext(ctx, "fs move copy failed", "module", fsModule,
				"source", source, "destination", destination, "error", copyErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the file %q could not be copied to %q", rawSource, rawDestination), copyErr)
		}
		slog.InfoContext(ctx, "fs move copied", "module", fsModule,
			"source", source, "destination", destination)
		return jsonResult(map[string]any{
			"source":      rawSource,
			"destination": rawDestination,
			"copy":        true,
		})
	}

	crossFilesystem := false
	if renameErr := os.Rename(source, destination); renameErr != nil {
		// file_move.go:87-110 falls back only for a genuine EXDEV. The
		// platform-specific helper follows file_move_windows.go:15-23 on Windows
		// and file_move_unix.go:10-17 on Unix; unrelated rename failures surface.
		if !isEXDEV(renameErr) {
			slog.ErrorContext(ctx, "fs move rename failed", "module", fsModule,
				"source", source, "destination", destination, "error", renameErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the file %q could not be moved to %q", rawSource, rawDestination), renameErr)
		}
		crossFilesystem = true
		if copyErr := copyFile(source, destination); copyErr != nil {
			slog.ErrorContext(ctx, "fs move cross-filesystem copy failed", "module", fsModule,
				"source", source, "destination", destination, "error", copyErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the file %q could not be copied to %q for cross-filesystem move", rawSource, rawDestination), copyErr)
		}
		if removeErr := os.Remove(source); removeErr != nil {
			slog.ErrorContext(ctx, "fs move source cleanup failed", "module", fsModule,
				"source", source, "error", removeErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the source file %q could not be removed after copying to %q", rawSource, rawDestination), removeErr)
		}
	}

	slog.InfoContext(ctx, "fs move completed", "module", fsModule,
		"source", source, "destination", destination, "cross_filesystem", crossFilesystem)
	return jsonResult(map[string]any{
		"source":           rawSource,
		"destination":      rawDestination,
		"copy":             false,
		"cross_filesystem": crossFilesystem,
	})
}

// copyFile copies src to dst and intentionally does not preserve permissions,
// matching the quarry implementation's 0644 destination mode.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open destination: %w", err)
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return fmt.Errorf("copy data: %w", err)
	}
	return out.Sync()
}
