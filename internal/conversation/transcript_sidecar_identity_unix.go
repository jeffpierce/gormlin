//go:build linux || darwin

package conversation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func transcriptSidecarFileID(file *os.File, _ os.FileInfo) (string, string, error) {
	var info unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &info); err != nil {
		return "", "", err
	}
	return fmt.Sprintf("%x:%x", info.Dev, info.Ino),
		fmt.Sprintf("%d:%d:%d:%d", info.Mtim.Sec, info.Mtim.Nsec, info.Ctim.Sec, info.Ctim.Nsec), nil
}

func replaceTranscriptSidecar(from, to string) error {
	return os.Rename(from, to)
}

func syncSidecarDirectory(to string) error {
	dir, err := os.Open(filepath.Dir(to))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
