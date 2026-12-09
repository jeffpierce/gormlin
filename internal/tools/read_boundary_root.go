package tools

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// Derive both the name and the identity from the same directory handle. A
// second name-based lookup would let a junction replacement set the identity
// for a different directory. There is no spelling fallback for an absent root.
func openBoundaryFolder(path, class, rule string) (boundaryFolder, bool) {
	root, err := localFS.openRoot(path)
	if err != nil {
		return boundaryFolder{}, false
	}
	defer root.Close()
	self, err := root.Open(".")
	if err != nil {
		return boundaryFolder{}, false
	}
	defer self.Close()
	resolved, err := pathid.FinalPath(self)
	if errors.Is(err, pathid.ErrUnsupported) {
		// The name is only used for classification. Identity still comes
		// from the opened directory.
		resolved, err = localFS.resolve(path)
	}
	if err != nil {
		return boundaryFolder{}, false
	}
	info, err := self.Stat()
	if err != nil {
		return boundaryFolder{}, false
	}
	return boundaryFolder{path: resolved, class: class, rule: rule, info: info}, true
}
