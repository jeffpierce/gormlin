package appdata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// A whole copied or conflicting directory is handled once. Never revisit its
// descendants through the source node retained at the normal destination.
func mergeInterruptedTarget(ctx context.Context, stage, existing string) error {
	conflicts, err := conflictDirectory(stage, existing)
	if err != nil {
		return err
	}
	return filepath.WalkDir(existing, func(oldPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("appdata: enumerate interrupted target: %w", walkErr)
		}
		if oldPath == existing {
			return nil
		}
		rel, err := filepath.Rel(existing, oldPath)
		if err != nil {
			return err
		}
		descend, err := mergeNode(ctx, stage, conflicts, oldPath, rel)
		if err != nil {
			return err
		}
		if entry.IsDir() && !descend {
			return filepath.SkipDir
		}
		return nil
	})
}

func mergeNode(ctx context.Context, stage, conflicts, oldPath, rel string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	info, err := os.Lstat(oldPath)
	if err != nil {
		return false, err
	}
	if skip, err := runtimeOwnershipEntry(rel, info); err != nil || skip {
		return false, err
	}
	destination, err := stagedEntryPath(stage, rel)
	if err != nil {
		return false, err
	}
	current, currentErr := os.Lstat(destination)
	if errors.Is(currentErr, os.ErrNotExist) {
		return false, cloneNode(ctx, stage, oldPath, destination, info)
	}
	if currentErr != nil {
		return false, currentErr
	}
	if info.IsDir() && current.IsDir() {
		return true, nil
	}
	equal, err := sameNode(oldPath, destination, info, current)
	if err != nil || equal {
		return false, err
	}
	// This namespace is absent from both inputs, so pre-existing links or
	// conflict archives cannot redirect or silently suppress either copy.
	sourceCopy := filepath.Join(stage, conflicts, "source", rel)
	targetCopy := filepath.Join(stage, conflicts, "target", rel)
	if err := cloneNode(ctx, stage, destination, sourceCopy, current); err != nil {
		return false, err
	}
	if err := cloneNode(ctx, stage, oldPath, targetCopy, info); err != nil {
		return false, err
	}
	slog.Warn("profile adoption preserved conflicting entries", "module", "appdata",
		"entry", rel, "conflicts", conflicts, "selected", "source")
	return false, nil
}

func conflictDirectory(stage, existing string) (string, error) {
	for n := 0; ; n++ {
		name := ".gormlin-adoption-conflicts"
		if n > 0 {
			name = fmt.Sprintf("%s-%d", name, n)
		}
		available := true
		for _, root := range []string{stage, existing} {
			_, err := os.Lstat(filepath.Join(root, name))
			if err == nil {
				available = false
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
		if available {
			return name, nil
		}
	}
}

func sameNode(a, b string, ai, bi os.FileInfo) (bool, error) {
	if ai.Mode().Type() != bi.Mode().Type() {
		return false, nil
	}
	if ai.IsDir() {
		return true, nil
	}
	if ai.Mode()&os.ModeSymlink != 0 {
		al, err := os.Readlink(a)
		if err != nil {
			return false, err
		}
		bl, err := os.Readlink(b)
		if err != nil {
			return false, err
		}
		return al == bl, nil
	}
	if !ai.Mode().IsRegular() {
		return false, errors.New("appdata: unsupported interrupted target entry")
	}
	if ai.Size() != bi.Size() {
		return false, nil
	}
	af, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer af.Close()
	bf, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer bf.Close()
	return sameFileBytes(af, bf)
}

func cloneNode(ctx context.Context, stage, from, to string, info os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := prepareStageParents(stage, to); err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.Mkdir(to, 0o700); err != nil {
			return err
		}
		children, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, child := range children {
			childInfo, err := os.Lstat(filepath.Join(from, child.Name()))
			if err != nil {
				return err
			}
			if err := cloneNode(ctx, stage, filepath.Join(from, child.Name()), filepath.Join(to, child.Name()), childInfo); err != nil {
				return err
			}
		}
		return os.Chmod(to, info.Mode().Perm())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return os.Symlink(link, to)
	}
	if !info.Mode().IsRegular() {
		return errors.New("appdata: unsupported interrupted target entry")
	}
	if _, err := copyRegular(ctx, from, to, info); err != nil {
		return err
	}
	return nil
}

func manifestForTree(root string) (treeManifest, error) {
	var result treeManifest
	rootInfo, err := os.Stat(root)
	if err != nil {
		return result, err
	}
	var entries []treeEntry
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		entries = append(entries, treeEntry{path: path, info: info})
		if info.IsDir() {
			return nil
		}
		result.FileCount++
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			result.ByteCount += int64(len(link))
		} else {
			result.ByteCount += info.Size()
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	result.TreeSHA256, err = hashTree(root, entries, rootInfo.Mode())
	return result, err
}
