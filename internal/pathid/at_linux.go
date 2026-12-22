package pathid

import "golang.org/x/sys/unix"

// statAtFlags names a file without opening it for anything.
const statAtFlags = unix.O_PATH
