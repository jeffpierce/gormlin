package conversation

import (
	"errors"
	"log/slog"
	"os"
	"time"
)

// skipGzipArchiveBeforeBound avoids opening an immutable gzip archive that was
// last written before the earliest transcript write this lookup can need.
func skipGzipArchiveBeforeBound(archive, sourceRef string, notBefore time.Time) (bool, error) {
	if notBefore.IsZero() {
		return false, nil
	}
	if _, err := os.Stat(archive); err == nil {
		return false, nil // legacy plain archives remain readable and are not seek-costly gzip streams
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	info, err := os.Stat(archive + gzSuffix)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.ModTime().Before(notBefore) {
		return false, nil
	}
	slog.Default().Debug("conversation historical transcript archive skipped by time bound",
		"module", "conversation", "source_ref", sourceRef,
		"archive_modified_at", info.ModTime().UTC().Format(time.RFC3339Nano),
		"not_before", notBefore.UTC().Format(time.RFC3339Nano),
		"cause", "archive_modified_before_bound", "effect", "gzip_archive_not_opened")
	return true, nil
}
