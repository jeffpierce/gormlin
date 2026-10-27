package dag

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func logExportCause(err error) string {
	var e seam.TypedError
	if errors.As(err, &e) && strings.HasPrefix(e.UnderlyingCause.Type, "log_export_") {
		return e.UnderlyingCause.Type
	}
	return diagnosticCause(err)
}

func (s *Store) verifyExportObject(ctx context.Context, ref objects.Ref, expected []byte) error {
	data, err := s.objects.Read(ctx, ref)
	if err != nil {
		var objectErr *objects.Error
		if errors.As(err, &objectErr) && objectErr.Code == objects.CodeMissing {
			return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_missing", "The published transition log is unavailable.")
		}
		if errors.As(err, &objectErr) && objectErr.Code == objects.CodeCorrupt {
			return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_corrupt", "The published transition log failed immutable verification.")
		}
		return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_read", "The published transition log could not be verified.")
	}
	if int64(len(data)) != ref.Size || rawDigest(data) != ref.Digest || (expected != nil && string(data) != string(expected)) {
		return typed(seam.CodeRouteUnavailable, seam.PhaseCommit, "log_export_object_changed", "The published transition log failed immutable verification.")
	}
	return nil
}
