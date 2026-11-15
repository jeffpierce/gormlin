//go:build darwin || linux

package singleinstance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// Hold the previous release's inode-local claim too. This prevents an ordinary
// upgrade from creating two writers under different ownership namespaces.
// Adoption can replace a directory; retain every prior lock until shutdown.
type legacyClaims struct {
	mu    sync.Mutex
	files []*os.File
	roots []os.FileInfo
}

func (c *legacyClaims) claim(root string, create bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if create {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return err
		}
	}
	info, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) && !create {
		return nil
	}
	if err != nil {
		return err
	}
	for _, prior := range c.roots {
		if os.SameFile(prior, info) {
			return nil
		}
	}
	file, owned, err := lockRoot(Names{Mutex: filepath.Join(root, LegacyLockFilename)}, true)
	if err != nil {
		return fmt.Errorf("singleinstance: legacy ownership check: %w", err)
	}
	if !owned {
		return errors.New("singleinstance: an earlier Gormlin version owns this profile; stop it before launching or adopting with this version")
	}
	c.files = append(c.files, file)
	c.roots = append(c.roots, info)
	return nil
}

func (c *legacyClaims) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var result error
	for _, file := range c.files {
		result = errors.Join(result, syscall.Flock(int(file.Fd()), syscall.LOCK_UN), file.Close())
	}
	c.files = nil
	return result
}
