//go:build darwin || linux

package singleinstance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func unixNames(dataRoot string, create bool) (Names, string, error) {
	root, err := filepath.Abs(filepath.Clean(strings.TrimSpace(dataRoot)))
	if err != nil {
		return Names{}, "", err
	}
	if create {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return Names{}, "", fmt.Errorf("singleinstance: create data root: %w", err)
		}
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return Names{}, "", fmt.Errorf("singleinstance: resolve data root: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return Names{}, "", err
	}
	identity, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return Names{}, "", errors.New("singleinstance: data root has no stable directory identity")
	}
	keyBytes := sha256.Sum256([]byte(fmt.Sprintf("%d:%d", identity.Dev, identity.Ino)))
	key := hex.EncodeToString(keyBytes[:])
	lockPath := filepath.Join(root, ".gormlin-singleinstance.lock")
	// The short socket path keeps macOS sockaddr_un limits safe. The full
	// inode digest makes aliases of one data root converge to the same socket.
	socketPath := filepath.Join("/tmp", "gormlin-"+key+".sock")
	return Names{Key: key, Mutex: lockPath, Pipe: socketPath}, root, nil
}

func platformNamesFor(dataRoot string) (Names, bool) {
	names, _, err := unixNames(dataRoot, false)
	if err != nil {
		return Names{}, true
	}
	return names, true
}

func lockRoot(names Names, create bool) (*os.File, bool, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	file, err := os.OpenFile(names.Mutex, flags, 0o600)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return file, true, nil
	}
	_ = file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return nil, false, nil
	}
	return nil, false, err
}

// removeStaleSocket reports whether a socket was left behind. The caller holds
// the root lock, so a leftover socket means its previous owner exited without
// releasing it: a crash, a kill, or a force quit.
func removeStaleSocket(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return false, fmt.Errorf("singleinstance: refusing to replace non-socket at %s", path)
	}
	return true, os.Remove(path)
}
