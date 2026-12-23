package fs

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// statRead checks the caller's directory or glob prefix before probing its
// metadata. The actual walk checks again before reading any entries.
func statRead(ctx context.Context, action, path string) (fs.FileInfo, error) {
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		return statChecked(ctx, action, path, boundary, boundary.CheckDecided(path))
	}
	return os.Stat(path)
}

// statBeside is statRead for a path that only helps to find the one to walk.
func statBeside(ctx context.Context, action, path string) (fs.FileInfo, error) {
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		return statChecked(ctx, action, path, boundary, boundary.Check(path))
	}
	return os.Stat(path)
}

func statChecked(ctx context.Context, action, path string, boundary *tools.ReadBoundary, verdict tools.ReadVerdict) (fs.FileInfo, error) {
	if !verdict.Allowed {
		return nil, readRefused(ctx, action, verdict)
	}
	info, err := boundary.Stat(verdict.Path)
	if errors.Is(err, pathid.ErrPathChanged) || errors.Is(err, pathid.ErrNetworkPath) {
		return nil, readRefused(ctx, action, tools.ReadVerdict{
			PathClass: tools.ReadPathLinkOutside, Rule: tools.ReadRuleBoundary,
			Cause:  "the metadata path changed after the boundary check: " + err.Error(),
			Reason: "the metadata path could no longer be proven inside the project folder or an added folder",
		})
	}
	if err == nil && !verdict.Names(info) {
		return nil, readRefused(ctx, action, verdict.Replaced(path))
	}
	return info, err
}

// authorizeListRoot asks for the decision about the folder the pattern names,
// when it is not the directory the call was decided about. One below that
// directory can be a link to a folder with rules of its own. The decision
// records where the folder is, and the walk opens nothing else.
func authorizeListRoot(ctx context.Context, dir, root string) error {
	authorize := tools.ExecutionContextFrom(ctx).AuthorizeAction
	if tools.ReadBoundaryFrom(ctx) == nil && !tools.HasPathRules(ctx) || authorize == nil || filepath.Clean(root) == filepath.Clean(dir) {
		return nil
	}
	if err := authorize(ctx, "fs", "list", map[string]any{"directory": root}); err != nil {
		slog.InfoContext(ctx, "fs list refused: the folder its pattern names is not permitted", "module", fsModule, "action", "list",
			"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true, "path", root, "cause", err)
		return newToolError(CodeDenied, err.Error(), nil)
	}
	return nil
}

func readDenied(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Code == CodeDenied
}

// OpenRead opens path for an fs read. At the Project tier the boundary opens
// it and confirms the open handle is where the check looked, so a link changed
// after the check cannot lead the read out. At the others the file is the one
// the operator's path rules decided about, when there are any. A refusal is a
// CodeDenied tool error in plain words; an open failure is returned as is.
func OpenRead(ctx context.Context, action, path string) (*os.File, error) {
	open := func(path string) (*os.File, tools.ReadVerdict, error) { return tools.OpenDecided(ctx, path) }
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		open = boundary.OpenDecided
	}
	file, verdict, err := open(path)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, readRefused(ctx, action, verdict)
	}
	return file, nil
}

func readRefused(ctx context.Context, action string, verdict tools.ReadVerdict) error {
	logReadRefusal(ctx, action, verdict)
	return &Error{Code: CodeDenied, Action: action, Refused: true,
		Message:       "fs " + action + " is refused: " + verdict.RefusalText("fs"),
		ReadPathClass: verdict.PathClass, ReadRule: verdict.Rule, ReadCause: verdict.Cause}
}

// ruledOut is a refusal of what the path rules did not decide about, which is
// logged where it was decided and nowhere else.
func ruledOut(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Refused && refusal.ReadRule == tools.ReadRulePermission
}

func logReadRefusal(ctx context.Context, action string, verdict tools.ReadVerdict) {
	message, attrs := "fs read refused by the project read boundary", verdict.Attrs()
	if verdict.Rule == tools.ReadRulePermission {
		message = "fs read refused: its path does not lead to a file the operator's rules decided about"
		if action != "read" {
			message = "fs change refused: its path does not lead to what the operator's rules decided about"
			attrs = append(attrs[:len(attrs)-1], "that place was not changed") // the effect comes last
		}
	}
	slog.InfoContext(ctx, message, append([]any{"module", fsModule, "action", action,
		"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true}, attrs...)...)
}
