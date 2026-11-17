package catalog

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

//go:embed local-file-kinds.v1.json
var localFileKindsJSON []byte

// LocalFileKinds is local-file-kinds.v1.json, the only definition of which
// local files Gormlin shows itself. The shell reads the same file.
type LocalFileKinds struct {
	Documents []string          `json:"documents"`
	Images    map[string]string `json:"images"`
	Pages     []string          `json:"pages"`
}

var loadLocalFileKinds = sync.OnceValue(func() LocalFileKinds {
	var kinds LocalFileKinds
	if err := json.Unmarshal(localFileKindsJSON, &kinds); err != nil {
		panic("catalog: local-file-kinds.v1.json: " + err.Error())
	}
	return kinds
})

func localFileExtension(path string) string {
	return strings.ToLower(filepath.Ext(path))
}

// IsLocalDocument reports whether the file is a Markdown document the app
// renders in its own document view.
func IsLocalDocument(path string) bool {
	return slices.Contains(loadLocalFileKinds().Documents, localFileExtension(path))
}

// LocalImageMediaType is the media type of an image the app draws itself, or
// "" when the file is not one.
func LocalImageMediaType(path string) string {
	return loadLocalFileKinds().Images[localFileExtension(path)]
}

// IsLocalBrowserFile reports whether a Browser tab shows the file by itself:
// an image or a page.
func IsLocalBrowserFile(path string) bool {
	return LocalImageMediaType(path) != "" || slices.Contains(loadLocalFileKinds().Pages, localFileExtension(path))
}
