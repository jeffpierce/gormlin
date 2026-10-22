package assets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

var renameRetryDelays = [...]time.Duration{25 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}

func publishMaterializedTree(ctx context.Context, bundle fs.FS, tempDir, target string, expectedFiles int) (bool, int, error) {
	for attempt := 0; ; attempt++ {
		err := os.Rename(tempDir, target)
		if err == nil {
			return true, attempt + 1, nil
		}
		matched, targetErr := matchesMaterializedTree(bundle, target, expectedFiles)
		if targetErr == nil && matched {
			return false, attempt + 1, nil
		}
		if targetErr != nil && !errors.Is(targetErr, fs.ErrNotExist) {
			return false, attempt + 1, fmt.Errorf("%w (target verification failed: %v)", err, targetErr)
		}
		if !os.IsPermission(err) || attempt >= len(renameRetryDelays) {
			return false, attempt + 1, err
		}
		timer := time.NewTimer(renameRetryDelays[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, attempt + 1, ctx.Err()
		case <-timer.C:
		}
	}
}

func matchesMaterializedTree(bundle fs.FS, target string, expectedFiles int) (bool, error) {
	info, err := os.Stat(target)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("assets: target is not a directory")
	}
	expected := make(map[string]struct{}, expectedFiles)
	if err := fs.WalkDir(bundle, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			expected[name] = struct{}{}
		}
		return nil
	}); err != nil {
		return false, err
	}
	if len(expected) != expectedFiles {
		return false, fmt.Errorf("assets: embedded file count changed during materialization")
	}
	seen := 0
	err = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == target || entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() {
			return fmt.Errorf("assets: target contains a non-regular file")
		}
		rel, relErr := filepath.Rel(target, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if _, ok := expected[rel]; !ok {
			return fmt.Errorf("assets: target contains an unexpected file")
		}
		want, readErr := fs.ReadFile(bundle, rel)
		if readErr != nil {
			return readErr
		}
		got, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("assets: target file differs from embedded bundle")
		}
		seen++
		return nil
	})
	if err != nil {
		return false, err
	}
	if seen != expectedFiles {
		return false, fmt.Errorf("assets: target is incomplete")
	}
	return true, nil
}
