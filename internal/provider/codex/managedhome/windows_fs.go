//go:build windows

package managedhome

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func managedRoot(root string, create bool) error {
	volume := filepath.VolumeName(root)
	if volume == "" {
		return resourceFailure("root_invalid")
	}
	base := volume + string(filepath.Separator)
	rel, err := filepath.Rel(base, root)
	if err != nil {
		return resourceFailure("root_invalid")
	}
	if rel == "." {
		return secureDirectory(root, false)
	}
	current := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." || part == ".." {
			return resourceFailure("root_invalid")
		}
		current = filepath.Join(current, part)
		if _, err := os.Lstat(current); errors.Is(err, os.ErrNotExist) {
			if !create {
				return resourceFailure("root_missing")
			}
			if err := os.Mkdir(current, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return resourceFailure("root_create_failed")
			}
		}
		if err := secureDirectory(current, false); err != nil {
			return resourceFailure("root_path_unsafe")
		}
	}
	return nil
}

func secureDirectory(path string, create bool) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) && create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return resourceFailure("home_create_failed")
		}
	}
	if err := secureEntry(path); err != nil {
		return resourceFailure("home_path_unsafe")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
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
		return resourceFailure("reparse_path_rejected")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return resourceFailure("path_invalid")
	}
	attrs, err := windows.GetFileAttributes(name)
	if err != nil {
		return err
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return resourceFailure("reparse_path_rejected")
	}
	return nil
}

func openExclusive(path string) (io.Closer, error) {
	if err := secureEntry(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = windows.CloseHandle(handle)
		return nil, resourceFailure("home_lock_unsafe")
	}
	return os.NewFile(uintptr(handle), path), nil
}

func atomicWrite(path string, data []byte, replace bool) error {
	if len(data) > maxManifestBytes || len(data) > maxMarkerBytes {
		return resourceFailure("file_too_large")
	}
	if err := secureEntry(filepath.Dir(path)); err != nil {
		return err
	}
	if err := secureEntry(path); err == nil && !replace {
		return resourceFailure("file_exists")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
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
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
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
	sourceName, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	destName, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	if err := windows.MoveFileEx(sourceName, destName, flags); err != nil {
		return err
	}
	cleanup = false
	return nil
}
