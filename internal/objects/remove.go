package objects

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// PathForDigest is the object's file for a digest alone (the size and media type of a Ref are
// not needed to find it).
func (s Store) PathForDigest(digest string) (string, error) {
	if len(digest) != 64 || digest != strings.ToLower(digest) {
		return "", failure("path", CodeInvalid, nil)
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return "", failure("path", CodeInvalid, nil)
	}
	if s.Root == "" || !filepath.IsAbs(s.Root) {
		return "", failure("path", CodeInvalid, nil)
	}
	return filepath.Join(s.Root, "sha256", digest[:2], digest[2:4], digest), nil
}

// RemoveDigest deletes one object and reports the bytes it freed (0 with a nil error when it was
// already gone). Objects are immutable and shared by name, so the caller must know that nothing
// still refers to the digest; the store keeps no reference counts.
func (s Store) RemoveDigest(digest string) (int64, error) {
	path, err := s.PathForDigest(digest)
	if err != nil {
		return 0, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, failure("remove", CodeIO, err)
	}
	if !info.Mode().IsRegular() {
		return 0, failure("remove", CodeCorrupt, nil)
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, failure("remove", CodeIO, err)
	}
	return info.Size(), nil
}
