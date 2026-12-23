package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// PassedLink is a link that is followed on the way to a path. Path is where the
// link itself lies, every link before it followed.
type PassedLink struct {
	Path string
	Info fs.FileInfo // of the link
}

// PassedLinks are the links the system follows to get to path, its last name
// included, in order. It ends where nothing is there yet, or in a loop.
func PassedLinks(path string) []PassedLink {
	path, err := absolute(path)
	if err != nil {
		return nil
	}
	var passed []PassedLink
	volume := filepath.VolumeName(path)
	at, names := volume+string(filepath.Separator), splitNames(path[len(volume):])
	for len(names) > 0 && len(passed) < 64 {
		entry := filepath.Join(at, names[0])
		if names[0] == ".." {
			at, names = filepath.Dir(at), names[1:]
			continue
		}
		names = names[1:]
		info, err := os.Lstat(entry)
		if errors.Is(err, fs.ErrNotExist) {
			return passed
		}
		target := ""
		if err == nil && (info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || isReparsePoint(info)) {
			target, _ = os.Readlink(entry) // data in place when it cannot be read, as a file of a cloud drive
		}
		if target == "" {
			at = entry
			continue
		}
		passed = append(passed, PassedLink{entry, info})
		target = filepath.FromSlash(target)
		volume = filepath.VolumeName(target)
		switch {
		case volume != "":
			at = volume + string(filepath.Separator)
		case strings.HasPrefix(target, string(filepath.Separator)):
			at = filepath.VolumeName(at) + string(filepath.Separator)
		}
		names = append(splitNames(target[len(volume):]), names...)
	}
	return passed
}
