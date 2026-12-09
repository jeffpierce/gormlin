package fs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const fsModule = "tools.fs"

// Move is the filesystem move action. It follows the old file tool's ordering:
// validate both paths, preserve an existing destination unless overwrite is
// explicit, create the destination parent, then prefer rename over copying.
// It ports the earlier implementation's move, including its copy helper.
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

	unlock, err := beginMutation(ctx, "move")
	if err != nil {
		return tools.ToolResult{}, err
	}
	defer unlock()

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

	if sameErr := rejectSameFile(source, destination); sameErr != nil {
		slog.InfoContext(ctx, "fs move rejected same file", "module", fsModule, "source", source, "destination", destination, "receipt", true)
		return tools.ToolResult{}, mutationError("source and destination identify the same file; no bytes changed", sameErr)
	}
	if _, statErr := os.Lstat(destination); statErr == nil && !overwrite {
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
		if _, copyErr := copyFile(ctx, source, destination, overwrite); copyErr != nil {
			slog.ErrorContext(ctx, "fs move copy failed", "module", fsModule,
				"source", source, "destination", destination, "error", copyErr)
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be copied to %q", rawSource, rawDestination), copyErr)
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
	if renameErr := publishFile(source, destination, overwrite); renameErr != nil {
		// file_move.go:87-110 falls back only for a genuine EXDEV. The
		// platform-specific helper follows file_move_windows.go:15-23 on Windows
		// and file_move_unix.go:10-17 on Unix; unrelated rename failures surface.
		if !isEXDEV(renameErr) {
			slog.ErrorContext(ctx, "fs move rename failed", "module", fsModule,
				"source", source, "destination", destination, "error", renameErr)
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be moved to %q", rawSource, rawDestination), renameErr)
		}
		crossFilesystem = true
		copiedSource, copyErr := copyFile(ctx, source, destination, overwrite)
		if copyErr != nil {
			slog.ErrorContext(ctx, "fs move cross-filesystem copy failed", "module", fsModule,
				"source", source, "destination", destination, "error", copyErr)
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be copied to %q for cross-filesystem move", rawSource, rawDestination), copyErr)
		}
		if err := copiedSource.check(source); err != nil {
			return tools.ToolResult{}, mutationError("destination copy published, but source changed and was retained", fmt.Errorf("destination %q exists; source %q retained: %w", destination, source, err))
		}
		if removeErr := os.Remove(source); removeErr != nil {
			slog.ErrorContext(ctx, "fs move source cleanup failed", "module", fsModule,
				"source", source, "error", removeErr)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the source file %q could not be removed after copying to %q", rawSource, rawDestination), removeErr)
		}
	}
	// Flush both directories the move changed. Cross-filesystem moves already
	// flushed the destination when the copy was published.
	if !crossFilesystem {
		if err := syncParent(destination); err != nil {
			return tools.ToolResult{}, mutationError("moved", err)
		}
	}
	if filepath.Dir(source) != filepath.Dir(destination) || crossFilesystem {
		if err := syncParent(source); err != nil {
			return tools.ToolResult{}, mutationError("moved", err)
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
