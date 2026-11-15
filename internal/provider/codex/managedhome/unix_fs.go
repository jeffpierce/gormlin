//go:build unix

package managedhome

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func managedRoot(root string, create bool) error {
	if create {
		if err := os.MkdirAll(root, 0700); err != nil {
			return resourceCause("root_create_failed", err)
		}
	}
	return secureDirectory(root, false)
}

func secureDirectory(path string, create bool) error {
	if create {
		if err := os.MkdirAll(path, 0700); err != nil {
			return resourceCause("home_create_failed", err)
		}
	}
	info, err := os.Stat(path) // Follow the operator's symlinked home/root.
	if err != nil {
		return resourceCause("home_stat_failed", err)
	}
	if !info.IsDir() {
		return resourceFailure("home_not_directory")
	}
	return nil
}

func secureEntry(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return resourceFailure("symlink_path_rejected")
	}
	return nil
}

func openExclusive(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, resourceCause("home_lock_open_failed", err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, resourceCause("home_lock_unsafe", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		cause := "home_lock_failed"
		if errors.Is(err, syscall.EWOULDBLOCK) {
			cause = "home_lock_held_by_other_process"
		}
		return nil, resourceCause(cause, err)
	}
	return f, nil
}

func atomicWrite(path string, data []byte, replace bool) error {
	if len(data) > maxManifestBytes || len(data) > maxMarkerBytes {
		return resourceFailure("file_too_large")
	}
	nonce, err := newNonce()
	if err != nil {
		return err
	}
	tmp := path + ".tmp-" + nonce
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if !replace {
		if _, err := os.Stat(path); err == nil {
			return resourceFailure("file_exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func processGone(pid int) (bool, error) {
	if pid <= 0 {
		return false, resourceFailure("process_id_invalid")
	}
	err := syscall.Kill(pid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return true, nil
	}
	return false, err
}
