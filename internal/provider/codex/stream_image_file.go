package codex

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readSavedImage reads the image file a Codex imageGeneration item names in
// savedPath, within seam.MaxGeneratedImageBytes. Codex wrote the file itself
// (the model does not choose the path); Gormlin still reads only an absolute
// path to a regular file (no symlink, device or directory), and the host store
// then sniffs the bytes and refuses anything that is not a PNG, JPEG, GIF or
// WebP image. It returns the bytes, or a bounded cause code.
func readSavedImage(path string) ([]byte, string) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, "saved_path_not_absolute"
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, "saved_path_unreadable"
	}
	if !info.Mode().IsRegular() {
		return nil, "saved_path_not_regular_file"
	}
	if info.Size() > seam.MaxGeneratedImageBytes {
		return nil, "saved_path_too_large"
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, "saved_path_unreadable"
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, seam.MaxGeneratedImageBytes+1))
	if err != nil {
		return nil, "saved_path_unreadable"
	}
	if int64(len(data)) > seam.MaxGeneratedImageBytes {
		return nil, "saved_path_too_large"
	}
	if len(data) == 0 {
		return nil, "saved_path_empty"
	}
	return data, ""
}

// boundedFileID keeps a Codex attachment id printable and short for receipts
// and the transcript sentence.
func boundedFileID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 128 || strings.ContainsAny(id, "\r\n\x00") {
		return ""
	}
	return id
}

var codexVersionToken = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){1,3}(?:[-+][0-9A-Za-z.-]+)?$`)

// codexVersionOf reads the answering app-server's version from its initialize
// userAgent ("<originator>/<version> (<os>; <arch>) ..."), when the transport
// reports one. It returns "" when unknown and "unrecognized" for another shape.
func codexVersionOf(transport Transport) string {
	agent, ok := transport.(interface{ ServerUserAgent() string })
	if !ok {
		return ""
	}
	raw := strings.TrimSpace(agent.ServerUserAgent())
	if raw == "" {
		return ""
	}
	first, _, _ := strings.Cut(raw, " ")
	_, version, found := strings.Cut(first, "/")
	if !found || len(version) > 64 || !codexVersionToken.MatchString(version) {
		return "unrecognized"
	}
	return version
}
