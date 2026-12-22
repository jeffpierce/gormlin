//go:build windows

package portablepwsh

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// limits bound an extraction. PowerShell 7.6.11 x64 is 661 entries, 257 MB.
type limits struct {
	entries int
	bytes   int64
}

var defaultLimits = limits{entries: 5000, bytes: 700 << 20}

// extract unpacks the archive into the new folder dest. An entry that would
// land outside dest, is not a plain file or folder, or passes a limit refuses
// the whole archive.
func extract(archive io.ReaderAt, size int64, dest string, limit limits) (files int, total int64, err error) {
	reader, err := zip.NewReader(archive, size)
	if err != nil {
		return 0, 0, err
	}
	if len(reader.File) > limit.entries {
		return 0, 0, fmt.Errorf("the archive has %d entries, more than the %d allowed", len(reader.File), limit.entries)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		return 0, 0, err
	}
	for _, entry := range reader.File {
		name := filepath.FromSlash(strings.TrimSuffix(entry.Name, "/"))
		if !filepath.IsLocal(name) || strings.Contains(name, ":") {
			return 0, 0, fmt.Errorf("the archive entry %q points outside the install folder", entry.Name)
		}
		path := filepath.Join(dest, name)
		if entry.Mode().IsDir() {
			if err := os.MkdirAll(path, 0o700); err != nil {
				return 0, 0, err
			}
			continue
		}
		if !entry.Mode().IsRegular() {
			return 0, 0, fmt.Errorf("the archive entry %q is not a plain file", entry.Name)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return 0, 0, err
		}
		n, err := extractFile(entry, path, limit.bytes-total)
		if err != nil {
			return 0, 0, fmt.Errorf("archive entry %q: %w", entry.Name, err)
		}
		files, total = files+1, total+n
	}
	return files, total, nil
}

func extractFile(entry *zip.File, path string, room int64) (int64, error) {
	in, err := entry.Open()
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, room+1))
	if err == nil && n > room {
		err = errors.New("the archive unpacks to more than the allowed size")
	}
	return n, errors.Join(err, out.Close())
}
