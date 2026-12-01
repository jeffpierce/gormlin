package artifactsvc

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objectserve"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

const (
	archiveEntriesInline = 20
	archiveEntriesFull   = 500
	archiveEntriesCount  = 200000   // stop counting here and say "more"
	archiveDirectoryMax  = 32 << 20 // zip central directory the preview will load
	archiveInflateMax    = 1 << 30  // bytes a tar.gz listing may decompress
)

// previewArchive lists a zip, tar, tar.gz or gzip file's entries by name and
// size. Nothing is ever extracted to disk or into memory beyond headers.
func (s *Service) previewArchive(ctx context.Context, rc artifact.Receipt, mode seam.ArtifactPreviewMode) (*payload, bool, error) {
	limit := archiveEntriesFull
	if mode == seam.ArtifactPreviewInline {
		limit = archiveEntriesInline
	}
	return s.cachedPreview(ctx, rc, "archive", fmt.Sprintf("n%d", limit), func(ctx context.Context) (result, error) {
		obj, err := objectserve.Open(s.Objects.Root, rc.Digest)
		if err != nil {
			return result{}, objectError(err)
		}
		defer obj.Close()
		var entries []seam.ArtifactArchiveEntry
		var total int
		kind := archiveKind(rc, obj.File)
		switch kind {
		case "zip":
			entries, total, err = listZip(obj.File, obj.Size, limit)
		case "tar":
			entries, total, err = listTar(ctx, obj.File, limit)
		case "gz":
			entries, total, err = listGzip(ctx, obj.File, rc.Filename, limit)
		default:
			err = newPreviewError(codeUnsupportedP, "This archive format cannot be listed in the app. Open it in its own app or download it.",
				fmt.Errorf("no listing for archive type %q (%s)", extOf(rc.Filename), rc.MediaType))
		}
		if err != nil {
			return result{}, err
		}
		out := &payload{Kind: seam.ArtifactPreviewArchive, Entries: entries, TotalEntries: total, Truncated: total > len(entries)}
		size := 256
		for _, e := range entries {
			size += len(e.Name) + 32
		}
		return result{payload: out, size: size}, nil
	})
}

// archiveKind decides by content, not name: zip and gzip have fixed magic, tar
// has "ustar" at offset 257.
func archiveKind(rc artifact.Receipt, f *os.File) string {
	head := make([]byte, 512)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	switch {
	case len(head) >= 4 && head[0] == 'P' && head[1] == 'K' && (head[2] == 3 || head[2] == 5):
		return "zip"
	case len(head) >= 2 && head[0] == 0x1f && head[1] == 0x8b:
		return "gz"
	case len(head) >= 262 && string(head[257:262]) == "ustar":
		return "tar"
	case strings.HasSuffix(strings.ToLower(rc.Filename), ".tar") && len(head) >= 512:
		return "tar"
	}
	return ""
}

func listZip(f *os.File, size int64, limit int) ([]seam.ArtifactArchiveEntry, int, error) {
	if dir, ok := zipDirectorySize(f, size); ok && dir > archiveDirectoryMax {
		return nil, 0, newPreviewError("ERR-PREVIEW-ARCHIVE-LIMIT", friendly("ERR-PREVIEW-ARCHIVE-LIMIT"),
			fmt.Errorf("zip central directory is %d bytes (limit %d)", dir, archiveDirectoryMax))
	}
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return nil, 0, newPreviewError("ERR-PREVIEW-ARCHIVE-INVALID", friendly("ERR-PREVIEW-ARCHIVE-INVALID"), err)
	}
	entries := make([]seam.ArtifactArchiveEntry, 0, min(len(zr.File), limit))
	for i, zf := range zr.File {
		if i < limit {
			entries = append(entries, seam.ArtifactArchiveEntry{Name: displayName(zf.Name), Size: int64(zf.UncompressedSize64)})
		}
	}
	return entries, len(zr.File), nil
}

// zipDirectorySize reads the end-of-central-directory record to learn how big
// the central directory is before zip.NewReader loads all of it.
func zipDirectorySize(f *os.File, size int64) (int64, bool) {
	tail := int64(65557)
	if size < tail {
		tail = size
	}
	buf := make([]byte, tail)
	if _, err := f.ReadAt(buf, size-tail); err != nil && !errors.Is(err, io.EOF) {
		return 0, false
	}
	for i := len(buf) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(buf[i:]) == 0x06054b50 {
			return int64(binary.LittleEndian.Uint32(buf[i+12:])), true
		}
	}
	return 0, false
}

func listTar(ctx context.Context, r io.Reader, limit int) ([]seam.ArtifactArchiveEntry, int, error) {
	tr := tar.NewReader(r)
	var entries []seam.ArtifactArchiveEntry
	total := 0
	for total < archiveEntriesCount {
		if err := ctx.Err(); err != nil {
			return nil, 0, newPreviewError(CodeCancelled, "The preview was cancelled.", err)
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if total > 0 {
				break // a damaged tail still lists what came before it
			}
			return nil, 0, newPreviewError("ERR-PREVIEW-ARCHIVE-INVALID", friendly("ERR-PREVIEW-ARCHIVE-INVALID"), err)
		}
		total++
		if len(entries) < limit {
			entries = append(entries, seam.ArtifactArchiveEntry{Name: displayName(h.Name), Size: h.Size})
		}
	}
	return entries, total, nil
}

func listGzip(ctx context.Context, f *os.File, filename string, limit int) ([]seam.ArtifactArchiveEntry, int, error) {
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, 0, newPreviewError("ERR-PREVIEW-ARCHIVE-INVALID", friendly("ERR-PREVIEW-ARCHIVE-INVALID"), err)
	}
	defer zr.Close()
	br := bufio.NewReader(io.LimitReader(zr, archiveInflateMax))
	head, _ := br.Peek(512)
	if len(head) >= 262 && string(head[257:262]) == "ustar" {
		return listTar(ctx, br, limit)
	}
	name := zr.Name
	if name == "" {
		name = strings.TrimSuffix(filename, ".gz")
	}
	// A plain .gz holds one stream whose size is only known by inflating it.
	n, err := io.Copy(io.Discard, &ctxReader{ctx: ctx, r: br})
	if err != nil {
		return nil, 0, newPreviewError("ERR-PREVIEW-ARCHIVE-INVALID", friendly("ERR-PREVIEW-ARCHIVE-INVALID"), err)
	}
	return []seam.ArtifactArchiveEntry{{Name: displayName(name), Size: n}}, 1, nil
}
