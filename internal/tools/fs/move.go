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

	from, sourceErr := openMoveSource(ctx, source, copyMode)
	defer from.close()
	if readDenied(sourceErr) {
		return tools.ToolResult{}, sourceErr // logged where it was decided
	}
	if sourceErr != nil {
		slog.InfoContext(ctx, "fs move source unavailable", "module", fsModule, "receipt", true,
			"source", source, "destination", destination, "error", sourceErr)
		return tools.ToolResult{}, newToolError(CodePath,
			fmt.Sprintf("the source file %q could not be found or accessed", rawSource), sourceErr)
	}
	parentFailed := func(err error) (tools.ToolResult, error) {
		if readDenied(err) {
			return tools.ToolResult{}, err
		}
		slog.ErrorContext(ctx, "fs move destination parent failed", "module", fsModule,
			"destination", destination, "error", err)
		return tools.ToolResult{}, newToolError(CodePath,
			fmt.Sprintf("the destination directory for %q could not be created", rawDestination), err)
	}

	target := destination
	if copyMode && overwrite && (tools.ReadBoundaryFrom(ctx) != nil || tools.DecidedByRules(ctx, destination)) {
		// The copy goes to what a link at the destination leads to. That folder is
		// the one checked and held open, so the link is followed first.
		if target, err = writeTarget(ctx, "move", destination); err != nil {
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be copied to %q", rawSource, rawDestination), err)
		}
	}
	to, toName, err := openFolder(ctx, "move", target)
	defer func() { to.close() }()
	if err != nil && !os.IsNotExist(err) {
		return parentFailed(err)
	}
	if err == nil {
		if sameErr := rejectSameFile(from.info, to, toName); sameErr != nil {
			slog.InfoContext(ctx, "fs move rejected same file", "module", fsModule, "source", source, "destination", destination, "receipt", true)
			return tools.ToolResult{}, mutationError("source and destination identify the same file; no bytes changed", sameErr)
		}
		if _, statErr := to.lstat(toName); statErr == nil && !overwrite {
			slog.InfoContext(ctx, "fs move destination exists", "module", fsModule, "receipt", true,
				"destination", destination)
			return tools.ToolResult{}, newToolError(CodePath,
				fmt.Sprintf("the destination %q already exists; pass overwrite:true to replace it", rawDestination), nil)
		}
	}
	mutationStep("checked")
	if err := from.checkInside(ctx, to.real(toName)); err != nil {
		return tools.ToolResult{}, err // logged where it was decided
	}
	if !copyMode && tools.OtherVolume(source, destination) { // before a folder is made for it
		if err := from.checkLinked(ctx); err != nil {
			return tools.ToolResult{}, err // logged where it was decided
		}
	}
	mutationStep("judged")
	if err := to.make(); err != nil {
		return parentFailed(err)
	}

	if copyMode {
		// Explicit copy mode intentionally does not attempt rename, so the
		// cross_filesystem field is omitted: no cross-device result was observed.
		if _, copyErr := from.copyTo(ctx, to, toName, overwrite); copyErr != nil {
			if !ruledOut(copyErr) {
				slog.ErrorContext(ctx, "fs move copy failed", "module", fsModule,
					"source", source, "destination", destination, "error", copyErr)
			}
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be copied to %q", rawSource, rawDestination), copyErr)
		}
		slog.InfoContext(ctx, "fs move copied", "module", fsModule,
			"source", source, "destination", destination, "folder_handle", to.held())
		return jsonResult(map[string]any{
			"source":      rawSource,
			"destination": rawDestination,
			"copy":        true,
		})
	}

	crossFilesystem := false
	if renameErr := from.folder.rename(from.name, to, toName, overwrite, from.entry); renameErr != nil {
		// file_move.go:87-110 falls back only for a genuine EXDEV. The
		// platform-specific helper follows file_move_windows.go:15-23 on Windows
		// and file_move_unix.go:10-17 on Unix; unrelated rename failures surface.
		if !isEXDEV(renameErr) {
			if !ruledOut(renameErr) {
				slog.ErrorContext(ctx, "fs move rename failed", "module", fsModule,
					"source", source, "destination", destination, "error", renameErr)
			}
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be moved to %q", rawSource, rawDestination), renameErr)
		}
		crossFilesystem = true
		if err := from.checkLinked(ctx); err != nil {
			return tools.ToolResult{}, err // logged where it was decided
		}
		copiedSource, copyErr := from.copyTo(ctx, to, toName, overwrite)
		if copyErr != nil {
			if !ruledOut(copyErr) {
				slog.ErrorContext(ctx, "fs move cross-filesystem copy failed", "module", fsModule,
					"source", source, "destination", destination, "error", copyErr)
			}
			return tools.ToolResult{}, mutationError(fmt.Sprintf("the file %q could not be copied to %q for cross-filesystem move", rawSource, rawDestination), copyErr)
		}
		if retireErr := retireCopiedSource(from.folder, from.name, copiedSource, from.entry); retireErr != nil {
			slog.ErrorContext(ctx, "fs move source retirement failed", "module", fsModule,
				"source", source, "destination", destination, "cause", "cross_filesystem_source_retained", "error", retireErr)
			failure := mutationError(fmt.Sprintf("destination %q was written, but source %q was retained", destination, source), retireErr)
			return tools.ToolResult{}, tools.WithUncertainEffect(failure)
		}
	}
	mutationStep("published")
	// Flush both directories the move changed. Cross-filesystem moves already
	// flushed the destination when the copy was published.
	if !crossFilesystem {
		if err := to.sync(toName); err != nil {
			return tools.ToolResult{}, mutationError("moved", err)
		}
	}
	if filepath.Dir(source) != filepath.Dir(destination) || crossFilesystem {
		if err := from.folder.sync(from.name); err != nil {
			return tools.ToolResult{}, mutationError("moved", err)
		}
	}

	slog.InfoContext(ctx, "fs move completed", "module", fsModule,
		"source", source, "destination", destination, "folder_handle", to.held(), "cross_filesystem", crossFilesystem)
	return jsonResult(map[string]any{
		"source":           rawSource,
		"destination":      rawDestination,
		"copy":             false,
		"cross_filesystem": crossFilesystem,
	})
}
