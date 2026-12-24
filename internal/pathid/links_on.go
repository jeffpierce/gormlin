package pathid

import (
	"os"
	"path/filepath"
	"slices"
)

// LinksOn are the links path goes through, those that other links on it lead
// through included, each by the real path of the folder it lies in.
func LinksOn(path string) []string {
	var links []string
	var walk func(string)
	walk = func(path string) {
		parent := filepath.Dir(path)
		if parent == path {
			return
		}
		walk(parent)
		folder, err := ResolveLenient(parent)
		if err != nil {
			return
		}
		link := filepath.Join(folder, filepath.Base(path))
		target, err := os.Readlink(link)
		if err != nil || slices.Contains(links, link) {
			return
		}
		links = append(links, link)
		if place, err := linkTarget(filepath.VolumeName(folder), folder, target); err == nil {
			walk(filepath.Clean(place))
		}
	}
	if path, err := absolute(path); err == nil {
		walk(path)
	}
	return links
}

// HoldsEntry reports whether entry is the entry at path or lies in it. Neither
// is followed when it is a link.
func HoldsEntry(path, entry string) bool {
	info, err := os.Lstat(path)
	return err == nil && coveredByIdentity(info, entry, os.Lstat)
}
