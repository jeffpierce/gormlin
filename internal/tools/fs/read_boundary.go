package fs

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// statRead checks the caller's directory or glob prefix before probing its
// metadata. The actual walk checks again before reading any entries.
func statRead(ctx context.Context, action, path string) (fs.FileInfo, error) {
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		verdict := boundary.Check(path)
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
		return info, err
	}
	return os.Stat(path)
}

func readDenied(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Code == CodeDenied
}

// OpenRead opens path for an fs read. At the Project tier the boundary opens
// it and confirms the open handle is where the check looked, so a link changed
// after the check cannot lead the read out. A refusal is a CodeDenied tool
// error in plain words; an open failure is returned as is.
func OpenRead(ctx context.Context, action, path string) (*os.File, error) {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return os.Open(path)
	}
	file, verdict, err := boundary.Open(path)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, readRefused(ctx, action, verdict)
	}
	return file, nil
}

// publishMove renames source to destination: at the Project tier the file the
// boundary checked, otherwise by name.
func publishMove(ctx context.Context, source, destination string, overwrite bool) error {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return publishFile(source, destination, overwrite)
	}
	verdict, err := boundary.Move(source, destination, overwrite)
	if err == nil && !verdict.Allowed {
		return readRefused(ctx, "move", verdict)
	}
	return err
}

func readRefused(ctx context.Context, action string, verdict tools.ReadVerdict) error {
	logReadRefusal(ctx, action, verdict)
	return &Error{Code: CodeDenied, Action: action, Refused: true,
		Message:       "fs " + action + " is refused: " + verdict.RefusalText("fs"),
		ReadPathClass: verdict.PathClass, ReadRule: verdict.Rule, ReadCause: verdict.Cause}
}

func logReadRefusal(ctx context.Context, action string, verdict tools.ReadVerdict) {
	slog.InfoContext(ctx, "fs read refused by the project read boundary", append([]any{"module", fsModule, "action", action,
		"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true}, verdict.Attrs()...)...)
}
