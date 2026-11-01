package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PlaceholderError reports that the embedded frontend bundle (see embed.go's
// Bundle/IsPlaceholder contract, doc.go) is the build-time placeholder, not a
// real frontend build. Materializing a placeholder to disk would ship
// nothing useful, so Materialize refuses and names the fix.
type PlaceholderError struct{}

func (e *PlaceholderError) Error() string {
	return "assets: embedded bundle is a placeholder; run tools/build.ps1 to build the real frontend before materializing"
}

// Materialize writes the embedded frontend bundle (Bundle()) to a
// content-addressed folder under dataRoot and returns the folder's absolute
// path and the tree's content hash. It is idempotent: a second call against
// an unchanged bundle writes nothing and returns the same folder.
func Materialize(ctx context.Context, dataRoot string, log *slog.Logger) (folder string, contentHash string, err error) {
	return materializeFS(ctx, Bundle(), dataRoot, log)
}

// materializeFS is the seam Materialize calls through. Tests supply an
// fstest.MapFS here instead of the real embedded bundle from Bundle().
func materializeFS(ctx context.Context, fsys fs.FS, dataRoot string, log *slog.Logger) (string, string, error) {
	start := time.Now()
	logWith := log.With(seam.LogKeyModule, string(seam.ModuleAssets))

	if IsPlaceholder(fsys) {
		err := &PlaceholderError{}
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", err
	}

	hashHex, fileCount, totalBytes, err := hashTree(fsys)
	if err != nil {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", fmt.Errorf("assets: hash bundle tree: %w", err)
	}

	uiRoot := filepath.Join(dataRoot, "ui")
	absFolder, err := filepath.Abs(filepath.Join(uiRoot, hashHex[:12]))
	if err != nil {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", fmt.Errorf("assets: resolve folder path: %w", err)
	}

	if _, statErr := os.Stat(absFolder); statErr == nil {
		matches, verifyErr := matchesMaterializedTree(fsys, absFolder, fileCount)
		if verifyErr != nil || !matches {
			if verifyErr == nil {
				verifyErr = fmt.Errorf("assets: target contents do not match embedded bundle")
			}
			logWith.ErrorContext(ctx, "assets.materialize",
				"error_type", fmt.Sprintf("%T", verifyErr), "error", verifyErr.Error(), "target", absFolder)
			return "", "", fmt.Errorf("assets: existing content-addressed folder does not match bundle: %w", verifyErr)
		}
		logReceipt(ctx, logWith, fileCount, totalBytes, hashHex, absFolder, false, start)
		pruneOtherBundles(ctx, logWith, uiRoot, hashHex[:12])
		return absFolder, hashHex, nil
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", statErr), "error", statErr.Error())
		return "", "", fmt.Errorf("assets: stat target folder: %w", statErr)
	}

	if err := os.MkdirAll(uiRoot, 0o755); err != nil {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", fmt.Errorf("assets: create ui root: %w", err)
	}

	tempDir, err := os.MkdirTemp(uiRoot, "materialize-*")
	if err != nil {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", fmt.Errorf("assets: create temp dir: %w", err)
	}
	// A successful rename below moves tempDir out from under this name, so
	// RemoveAll is a no-op on success and best-effort cleanup on failure.
	// dataRoot is never touched by a delete on the success path.
	defer os.RemoveAll(tempDir)

	if err := writeTree(fsys, tempDir); err != nil {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", fmt.Errorf("assets: write bundle tree: %w", err)
	}

	created, attempts, err := publishMaterializedTree(ctx, fsys, tempDir, absFolder, fileCount)
	if err != nil {
		logWith.ErrorContext(ctx, "assets.materialize",
			"error_type", fmt.Sprintf("%T", err), "error", err.Error())
		return "", "", fmt.Errorf("assets: rename temp dir into place: %w", err)
	}
	if attempts > 1 {
		logWith.InfoContext(ctx, "assets.materialize.rename_retry_resolved",
			"attempts", attempts, "cause_type", "transient_rename_denied", "target", absFolder)
	}

	logReceipt(ctx, logWith, fileCount, totalBytes, hashHex, absFolder, created, start)
	pruneOtherBundles(ctx, logWith, uiRoot, hashHex[:12])
	return absFolder, hashHex, nil
}

// logReceipt emits the one required durable receipt line for a materialize
// call. No file bodies ever appear in these attributes.
func logReceipt(ctx context.Context, log *slog.Logger, fileCount int, totalBytes int64, hashHex, folder string, created bool, start time.Time) {
	log.InfoContext(ctx, "assets.materialize",
		"receipt", true,
		"file_count", fileCount,
		"bytes", totalBytes,
		"hash", hashHex,
		"folder", folder,
		"created", created,
		"duration_ms", time.Since(start).Milliseconds())
}

// hashTree computes sha256 over fsys in sorted path order: path bytes, a NUL
// separator, then content bytes, per file. fs.WalkDir already visits a
// directory's entries in lexical (sorted) order, so no extra sort is needed.
func hashTree(fsys fs.FS) (hashHex string, fileCount int, totalBytes int64, err error) {
	h := sha256.New()
	walkErr := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, readErr := fs.ReadFile(fsys, p)
		if readErr != nil {
			return fmt.Errorf("read %s: %w", p, readErr)
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write(data)
		fileCount++
		totalBytes += int64(len(data))
		return nil
	})
	if walkErr != nil {
		return "", 0, 0, walkErr
	}
	return hex.EncodeToString(h.Sum(nil)), fileCount, totalBytes, nil
}

// writeTree copies every regular file in fsys into destDir, recreating the
// directory structure as needed.
func writeTree(fsys fs.FS, destDir string) error {
	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(destDir, filepath.FromSlash(p))
		if d.IsDir() {
			if p == "." {
				return nil
			}
			return os.MkdirAll(target, 0o755)
		}
		data, readErr := fs.ReadFile(fsys, p)
		if readErr != nil {
			return fmt.Errorf("read %s: %w", p, readErr)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", p, err)
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", p, err)
		}
		return nil
	})
}
