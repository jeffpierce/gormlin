package appdata

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

func targetContainsDatabase(root string) (bool, error) {
	// settings.json at the root is the first thing a data root writes, so a
	// target that has one has been initialized by Gormlin.
	if _, err := os.Lstat(filepath.Join(root, "settings.json")); err == nil {
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("appdata: inspect target settings: %w", err)
	}
	found := false
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".db" || ext == ".sqlite" || ext == ".sqlite3" {
			found = true
			return filepath.SkipAll
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		var header [16]byte
		n, readErr := io.ReadFull(file, header[:])
		closeErr := file.Close()
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n == len(header) && bytes.Equal(header[:], []byte("SQLite format 3\x00")) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("appdata: inspect interrupted target: %w", err)
	}
	return found, nil
}

func sameFileBytes(a, b io.Reader) (bool, error) {
	const chunk = 64 * 1024
	x, y := make([]byte, chunk), make([]byte, chunk)
	for {
		nx, ex := io.ReadFull(a, x)
		ny, ey := io.ReadFull(b, y)
		if nx != ny || !bytes.Equal(x[:nx], y[:ny]) {
			return false, nil
		}
		if errors.Is(ex, io.EOF) || errors.Is(ex, io.ErrUnexpectedEOF) {
			return errors.Is(ey, io.EOF) || errors.Is(ey, io.ErrUnexpectedEOF), nil
		}
		if ex != nil || ey != nil {
			return false, errors.Join(ex, ey)
		}
	}
}

func parkTarget(target string) (string, error) {
	parent := filepath.Dir(target)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	resolvedParent, err = filepath.Abs(resolvedParent)
	if err != nil {
		return "", err
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	resolvedTarget, err = filepath.Abs(resolvedTarget)
	if err != nil {
		return "", err
	}
	if filepath.Dir(resolvedTarget) != resolvedParent {
		return "", errors.New("appdata: target path escaped its parent")
	}
	parked := filepath.Join(resolvedParent, "."+filepath.Base(target)+".gormlin-parked-"+time.Now().UTC().Format("20060102T150405.000000000"))
	if filepath.Dir(parked) != resolvedParent {
		return "", errors.New("appdata: parked target escaped its parent")
	}
	if err := os.Rename(resolvedTarget, parked); err != nil {
		return "", fmt.Errorf("appdata: preserve interrupted target: %w", err)
	}
	return parked, nil
}

func restoreParkedTarget(target string, ownership *singleinstance.Holder) error {
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(target)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("appdata: resolve target parent: %w", err)
	}
	resolvedParent, err = filepath.Abs(resolvedParent)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(resolvedParent)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("appdata: inspect parked targets: %w", err)
	}
	prefix := "." + filepath.Base(target) + ".gormlin-parked-"
	var candidates []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) && entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			candidates = append(candidates, entry.Name())
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.Strings(candidates)
	parked := filepath.Join(resolvedParent, candidates[len(candidates)-1])
	resolvedParked, err := filepath.Abs(parked)
	if err != nil {
		return err
	}
	if filepath.Dir(resolvedParked) != resolvedParent {
		return errors.New("appdata: parked target escaped its parent")
	}
	resolvedTarget := filepath.Join(resolvedParent, filepath.Base(target))
	if filepath.Dir(resolvedTarget) != resolvedParent {
		return errors.New("appdata: restore target escaped its parent")
	}
	if err := ownership.PrepareAdoptionStage(target, parked); err != nil {
		return fmt.Errorf("appdata: protect restored profile publication: %w", err)
	}
	if err := os.Rename(parked, resolvedTarget); err != nil {
		return fmt.Errorf("appdata: restore interrupted publication: %w", err)
	}
	return nil
}
