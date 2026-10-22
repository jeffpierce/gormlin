package appdata

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
)

func hashTree(root string, entries []treeEntry, rootMode os.FileMode) (string, error) {
	ordered := append([]treeEntry(nil), entries...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].path < ordered[j].path })
	h := sha256.New()
	writeTreeEntry(h, ".", "dir", rootMode.Perm().String(), nil)
	for _, entry := range ordered {
		rel, err := filepath.Rel(root, entry.path)
		if err != nil {
			return "", fmt.Errorf("appdata: hash staged path: %w", err)
		}
		kind := "file"
		var data []byte
		if entry.info.IsDir() {
			kind = "dir"
		} else if entry.info.Mode()&os.ModeSymlink != 0 {
			kind = "link"
			link, err := os.Readlink(entry.path)
			if err != nil {
				return "", fmt.Errorf("appdata: hash staged link: %w", err)
			}
			data = []byte(link)
		} else {
			file, err := os.Open(entry.path)
			if err != nil {
				return "", fmt.Errorf("appdata: hash staged file: %w", err)
			}
			digest := sha256.New()
			_, copyErr := io.Copy(digest, file)
			closeErr := file.Close()
			if copyErr != nil || closeErr != nil {
				return "", errors.Join(copyErr, closeErr)
			}
			data = []byte(hex.EncodeToString(digest.Sum(nil)))
		}
		writeTreeEntry(h, filepath.ToSlash(rel), kind, entry.info.Mode().Perm().String(), data)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeTreeEntry(h hash.Hash, name, kind, mode string, data []byte) {
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00", name, kind, mode, len(data))
	_, _ = h.Write(data)
	_, _ = h.Write([]byte{0})
}
