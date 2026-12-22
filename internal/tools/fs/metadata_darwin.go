package fs

/*
#include <copyfile.h>
*/
import "C"

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// carriedFlags are the user flags given to the replacement. Others describe
// the old inode (compression, dataless, tracking) or would block the write;
// an immutable or append-only destination makes the rename itself fail.
const carriedFlags = unix.UF_HIDDEN | unix.UF_NODUMP

// preserveMetadata copies owner, ACL, extended attributes and user flags from
// source to the stage in process; the stage already holds its data and mode.
// Both are used through open descriptors, so every value comes from the file
// that was opened. O_NONBLOCK keeps a source swapped for a FIFO from blocking
// open(2); stagedWrite's recheck then refuses the swap before publication.
func preserveMetadata(source, stage string, _ os.FileInfo) error {
	src, err := os.OpenFile(source, os.O_RDONLY|metadataSourceFlags, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(stage, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer dst.Close()
	return copyMetadata(src, dst)
}

const metadataSourceFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW

// copyMetadata is preserveMetadata for files that are already open.
func copyMetadata(src, dst *os.File) error {
	var from, to unix.Stat_t
	if err := unix.Fstat(int(src.Fd()), &from); err != nil {
		return err
	}
	if err := unix.Fstat(int(dst.Fd()), &to); err != nil {
		return err
	}
	if from.Uid != to.Uid || from.Gid != to.Gid {
		if err := unix.Fchown(int(dst.Fd()), int(from.Uid), int(from.Gid)); err != nil {
			return err
		}
	}
	if rc, errno := C.fcopyfile(C.int(src.Fd()), C.int(dst.Fd()), nil, C.COPYFILE_ACL|C.COPYFILE_XATTR); rc != 0 {
		return fmt.Errorf("preserve Darwin metadata: fcopyfile: %w", errno)
	}
	if flags := from.Flags & carriedFlags; flags != 0 {
		return unix.Fchflags(int(dst.Fd()), int(flags))
	}
	return nil
}
