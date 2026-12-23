package pathid

import (
	"io/fs"
	"os"
)

// Look is where path leads, links followed, and the metadata of what is there.
// Both come from one open handle, so they are about the same file or folder
// whatever is put in the path meanwhile. It needs no permission to read.
func Look(path string) (string, fs.FileInfo, error) {
	file, err := lookAt(path)
	if err != nil {
		return "", nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer file.Close()
	real, err := finalPath(file)
	if err != nil {
		return "", nil, err
	}
	info, err := file.Stat()
	return real, info, err
}
