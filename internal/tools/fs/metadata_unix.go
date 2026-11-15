//go:build linux

package fs

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const metadataCopiesData = false

func preserveMetadata(source, stage string, info os.FileInfo) error {
	stat := info.Sys().(*syscall.Stat_t)
	current, err := os.Stat(stage)
	if err != nil {
		return err
	}
	created := current.Sys().(*syscall.Stat_t)
	if stat.Uid != created.Uid || stat.Gid != created.Gid {
		if err := os.Chown(stage, int(stat.Uid), int(stat.Gid)); err != nil {
			return err
		}
	}
	// Include ACL/security xattrs, not only Unix mode bits. If metadata cannot
	// be copied, retain the original file rather than silently weakening it.
	n, err := unix.Listxattr(source, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil {
		return err
	}
	names := make([]byte, n)
	n, err = unix.Listxattr(source, names)
	if err != nil {
		return err
	}
	sourceNames := strings.Split(string(names[:n]), "\x00")
	wanted := make(map[string]bool)
	for _, name := range sourceNames {
		wanted[name] = true
	}
	stageSize, err := unix.Listxattr(stage, nil)
	if err != nil {
		return err
	}
	stageNames := make([]byte, stageSize)
	stageSize, err = unix.Listxattr(stage, stageNames)
	if err != nil {
		return err
	}
	for _, name := range strings.Split(string(stageNames[:stageSize]), "\x00") {
		if name != "" && !wanted[name] {
			if err := unix.Removexattr(stage, name); err != nil {
				return err
			}
		}
	}
	for _, name := range sourceNames {
		if name == "" {
			continue
		}
		size, err := unix.Getxattr(source, name, nil)
		if err != nil {
			return err
		}
		data := make([]byte, size)
		size, err = unix.Getxattr(source, name, data)
		if err != nil {
			return err
		}
		if err := unix.Setxattr(stage, name, data[:size], 0); err != nil {
			return err
		}
	}
	return nil
}
