//go:build !windows && !linux

package pathid

import "golang.org/x/sys/unix"

// statAtFlags opens the file to name it; one that cannot be read is an error.
const statAtFlags = unix.O_RDONLY
