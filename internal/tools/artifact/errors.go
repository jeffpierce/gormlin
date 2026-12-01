package artifact

import (
	"context"
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/objects"
	fsactions "github.com/jeffpierce/gormlin/internal/tools/fs"
)

func causeName(err error) string {
	var objectErr *objects.Error
	if errors.As(err, &objectErr) {
		return "objects." + objectErr.Code
	}
	var fsErr *fsactions.Error
	if errors.As(err, &fsErr) {
		if fsErr.Code == fsactions.CodePath {
			return "workspace_root_unavailable"
		}
		return "filesystem_refused"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline_exceeded"
	}
	if errors.Is(err, os.ErrNotExist) {
		return "file_not_found"
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission_denied"
	}
	switch err.Error() {
	case "invalid artifact id":
		return "invalid_id"
	case "artifact id already exists":
		return "id_conflict"
	case "artifact has no stored versions":
		return "record_has_no_versions"
	case "artifact version unavailable":
		return "version_unavailable"
	case "ERR-ARTIFACT-INVALID: unsupported artifact family":
		return "unsupported_family"
	case "ERR-ARTIFACT-INVALID: title must be 1–200 characters":
		return "invalid_title"
	case "ERR-ARTIFACT-OVERSIZE: file exceeds 128 MiB":
		return "size_limit"
	default:
		return "internal_failure"
	}
}
