package artifact

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	fsactions "github.com/jeffpierce/gormlin/internal/tools/fs"
)

func readSource(ctx context.Context, req request) ([]byte, string, string, *os.File, int64, error) {
	if req.Content != nil {
		b := []byte(*req.Content)
		return b, "content", "", nil, int64(len(b)), nil
	}
	path, err := fsactions.ResolvePath(ctx, req.Path)
	if err != nil {
		return nil, "", "", nil, 0, typedCause("ERR-ARTIFACT-PATH", "The source path is not permitted by fs.read.", err)
	}
	execution := tools.ExecutionContextFrom(ctx)
	if execution.AuthorizeAction == nil {
		return nil, "", "", nil, 0, typed("ERR-ARTIFACT-PATH", "The host could not verify the required fs.read authority.")
	}
	if err = execution.AuthorizeAction(ctx, "fs", "read", map[string]any{"path": path}); err != nil {
		return nil, "", "", nil, 0, typed("ERR-ARTIFACT-PATH", "The source path was refused by fs.read authority: "+err.Error())
	}
	// The file the check allowed is the file opened: at the Project tier the
	// read boundary opens it and confirms the handle is inside the boundary.
	f, err := fsactions.OpenRead(ctx, "read", path)
	if err != nil {
		var refused *fsactions.ToolError
		if errors.As(err, &refused) && refused.Code == fsactions.CodeDenied {
			return nil, "", "", nil, 0, typed("ERR-ARTIFACT-PATH", "The source path was refused by fs.read authority: "+err.Error())
		}
		return nil, "", "", nil, 0, typedCause("ERR-ARTIFACT-PATH", "The source file could not be accessed.", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, "", "", nil, 0, typedCause("ERR-ARTIFACT-PATH", "The source file could not be inspected.", err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, "", "", nil, 0, typed("ERR-ARTIFACT-PATH", "The source path must be a regular file.")
	}
	if info.Size() > MaxFile {
		_ = f.Close()
		return nil, "", "", nil, 0, typed("ERR-ARTIFACT-OVERSIZE", "File exceeds 128 MiB.")
	}
	return nil, "path", filepath.Base(path), f, info.Size(), nil
}
func titleFrom(title, hint string) string {
	if title != "" {
		return cleanReceiptText(title, 200)
	}
	base := filepath.Base(hint)
	if base == "." || base == "" {
		return "Artifact"
	}
	base = strings.TrimSuffix(base, filepath.Ext(base))
	if base == "" {
		return "Artifact"
	}
	return cleanReceiptText(base, 200)
}
func displayFilename(title, hint string, d detected) string {
	if hint == "" {
		return title + extensionFor(d)
	}
	base := filepath.Base(hint)
	if base == "." || base == string(filepath.Separator) || base == "" {
		base = title
	}
	if _, named := namedCodeLanguage(base); named {
		return base
	}
	if filepath.Ext(base) == "" {
		base += extensionFor(d)
	} else if d.extension != "" && filepath.Ext(strings.ToLower(base)) != d.extension {
		base = strings.TrimSuffix(base, filepath.Ext(base)) + d.extension
	}
	return base
}
func storeFailure(ctx context.Context, err error, id, operation string) error {
	if strings.HasPrefix(err.Error(), "ERR-ARTIFACT-OVERSIZE") {
		return typedCause("ERR-ARTIFACT-OVERSIZE", "Artifact exceeds its size limit.", err)
	}
	if strings.HasPrefix(err.Error(), "ERR-ARTIFACT-INVALID") {
		return typedCause("ERR-ARTIFACT-INVALID", err.Error(), err)
	}
	cause := causeName(err)
	if isActionableStoreFailure(err) && warnedStoreFailure.CompareAndSwap(false, true) {
		slog.WarnContext(ctx, "artifact store failure requires operator attention", "module", "artifact", "receipt", true, "id", id, "operation_id", operation, "cause", cause)
	}
	return typedCause("ERR-ARTIFACT-STORE", "Artifact store operation failed.", err)
}
func isActionableStoreFailure(err error) bool {
	var objectErr *objects.Error
	if errors.As(err, &objectErr) {
		return objectErr.Code == objects.CodeIO || objectErr.Code == objects.CodeCorrupt || objectErr.Code == objects.CodeMissing
	}
	return errors.Is(err, os.ErrPermission)
}
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
func jsonResult(value any) (tools.ToolResult, error) { return tools.JSONResult(value) }
func typed(code, msg string) error                   { return typedCause(code, msg, nil) }
func typedCause(code, msg string, cause error) error {
	underlying := seam.UnderlyingCause{Source: "internal/tools/artifact", Type: code}
	if cause != nil {
		underlying.Message = causeName(cause)
		underlying.CauseChain = []string{underlying.Message}
		if !strings.Contains(msg, underlying.Message) {
			msg += " Cause: " + underlying.Message + "."
		}
	}
	return seam.TypedError{Code: seam.Code(code), Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: msg, UnderlyingCause: underlying}
}
