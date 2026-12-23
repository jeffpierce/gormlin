package pathid

import (
	"io/fs"
	"os"
)

// These are for a call the operator set no read boundary for: it may follow a
// link to the network, and lists any file system.

// FollowAt opens what the entry name of dir leads to, links followed by the
// operating system from that folder. With read false it is only looked at,
// which needs no permission to read it.
func FollowAt(dir *os.Root, name string, read bool) (*os.File, error) {
	return followEntry(dir, name, read)
}

// ListAt lists dir through its handle. identified reports that the Info of an
// entry is what the listing itself says and tells which file it is; without it
// Info may look the entry up by its path, so it must not be used.
func ListAt(dir *os.Root) (entries []fs.DirEntry, identified bool, err error) { return listAt(dir) }
