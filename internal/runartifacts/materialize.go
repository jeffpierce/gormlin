package runartifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// materializeObject creates a deterministic human-named readonly view outside
// the CAS. Its directory is content-addressed inside this data root, avoiding
// long identity stacks while preserving immutable bytes and a readable filename.
func (s *Store) materializeObject(ctx context.Context, ref objects.Ref, name string) (string, error) {
	data, err := s.objects.Read(ctx, ref)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != ref.Digest || int64(len(data)) != ref.Size {
		return "", errors.New("run artifacts: retained object verification failed")
	}
	base := filepath.Dir(s.objects.Root)
	dir, target, err := retainedViewPath(base, ref.Digest, name)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if existing, readErr := os.ReadFile(target); readErr == nil {
		if digest(existing) != ref.Digest {
			return "", errors.New("run artifacts: immutable retained view has different bytes")
		}
		return target, nil
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return "", readErr
	}
	tmp, err := os.CreateTemp(dir, ".capture-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if err == nil {
		err = tmp.Chmod(0444)
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = os.Rename(tmpName, target); err != nil {
		if existing, readErr := os.ReadFile(target); readErr == nil && digest(existing) == ref.Digest {
			return target, nil
		}
		return "", fmt.Errorf("run artifacts: retain immutable file: %w", err)
	}
	return target, nil
}

func retainedViewPath(base, digestValue, name string) (string, string, error) {
	// Each byte version gets its own private directory. The digest already
	// distinguishes versions, so principal/run/snapshot IDs add path length but
	// no identity or collision protection. Older materialized paths are retained.
	name = filepath.Base(filepath.FromSlash(name))
	if name == "." || name == string(filepath.Separator) || name == "" {
		return "", "", errors.New("run artifacts: invalid retained filename")
	}
	dir := filepath.Join(base, "run-artifacts", "retained", safeComponent(digestValue))
	return dir, filepath.Join(dir, name), nil
}

func safeComponent(value string) string {
	if value == "" {
		value = "empty"
	}
	if filepath.Base(value) == value && !strings.ContainsAny(value, "\\/:\x00") {
		return value
	}
	return digest([]byte(value))
}

func shortIdentity(value seam.OpaqueID) string {
	text := string(value)
	if len(text) > 8 {
		return text[:8]
	}
	return safeComponent(text)
}
