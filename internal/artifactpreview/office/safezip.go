package office

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"time"
)

const (
	maxArchiveBytes     = 64 << 20
	maxExpandedBytes    = 128 << 20
	maxEntryBytes       = 32 << 20
	maxEntries          = 4096
	maxCompressionRatio = 200
)

type archive struct {
	ctx               context.Context
	entries           map[string][]byte
	parsedParts       map[string]node
	layoutMerges      map[string]mergedPlaceholder
	layoutMergeBuilds int
	expanded          int64
	theme             map[string]string
	colorMap          map[string]string
	styleFills        map[int]string
	styleLines        map[int]string
	outputBytes       int
	outputErr         error
}

func readArchive(ctx context.Context, src io.Reader) (*archive, error) {
	start := time.Now()
	raw, err := io.ReadAll(io.LimitReader(src, maxArchiveBytes+1))
	if err != nil {
		return nil, previewError(ErrArchiveInvalid, err)
	}
	if len(raw) > maxArchiveBytes {
		return nil, previewError(ErrArchiveLimit, fmt.Errorf("compressed archive exceeds %d bytes", maxArchiveBytes))
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, previewError(ErrArchiveInvalid, err)
	}
	if len(zr.File) > maxEntries {
		return nil, previewError(ErrArchiveLimit, fmt.Errorf("archive has %d entries; limit %d", len(zr.File), maxEntries))
	}
	out := &archive{entries: make(map[string][]byte, len(zr.File))}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, previewError(ErrDeadline, err)
		}
		name := strings.TrimSuffix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		clean := path.Clean(name)
		if strings.HasPrefix(name, "/") || clean == ".." || strings.HasPrefix(clean, "../") || clean != name {
			return nil, previewError(ErrArchiveInvalid, fmt.Errorf("unsafe archive entry path %q", f.Name))
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > maxEntryBytes || f.UncompressedSize64 > 0 && f.CompressedSize64 == 0 {
			return nil, previewError(ErrArchiveLimit, fmt.Errorf("entry %q exceeds size limits", f.Name))
		}
		if f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > maxCompressionRatio {
			return nil, previewError(ErrArchiveLimit, fmt.Errorf("entry %q exceeds compression ratio limit", f.Name))
		}
		if out.expanded+int64(f.UncompressedSize64) > maxExpandedBytes {
			return nil, previewError(ErrArchiveLimit, fmt.Errorf("expanded archive exceeds %d bytes", maxExpandedBytes))
		}
		rc, err := f.Open()
		if err != nil {
			return nil, previewError(ErrArchiveInvalid, err)
		}
		b, readErr := io.ReadAll(io.LimitReader(rc, maxEntryBytes+1))
		closeErr := rc.Close()
		if readErr != nil {
			return nil, previewError(ErrArchiveInvalid, readErr)
		}
		if closeErr != nil {
			return nil, previewError(ErrArchiveInvalid, closeErr)
		}
		if len(b) > maxEntryBytes || uint64(len(b)) != f.UncompressedSize64 {
			return nil, previewError(ErrArchiveLimit, fmt.Errorf("entry %q exceeded declared size", f.Name))
		}
		out.entries[clean] = b
		out.expanded += int64(len(b))
	}
	slog.Debug("office preview archive bounded and read", "input_bytes", len(raw), "expanded_bytes", out.expanded, "entries", len(out.entries), "elapsed_ms", time.Since(start).Milliseconds())
	return out, nil
}
