//go:build windows

package tools

import (
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// linkIndex is not needed on Windows: the file lists its own names.
type linkIndex struct{}

// credentialLinkClass checks every name of the open file against the
// credential locations. The bound is the file's names (pathid.LinkPaths, 1024
// at most), not the size of the credential locations.
func (b *ReadBoundary) credentialLinkClass(file *os.File) (string, error) {
	paths, err := pathid.LinkPaths(file)
	if err != nil {
		return "", err
	}
	for _, path := range paths {
		if class := b.insideCredential(path); class != "" {
			return class, nil
		}
	}
	return "", nil
}

// insideCredential reports the credential location path is inside, by
// spelling or by the identity of any of its folders.
func (b *ReadBoundary) insideCredential(path string) string {
	if class, ok := b.credentialBySpelling(path); ok {
		return class
	}
	for current := path; ; current = filepath.Dir(current) {
		if info := b.stat(current, false); info != nil {
			for _, root := range b.credentials {
				if root.info != nil && os.SameFile(info, root.info) {
					return root.class
				}
			}
		}
		if filepath.Dir(current) == current {
			return ""
		}
	}
}
