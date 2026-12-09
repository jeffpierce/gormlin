// Package ms365layout locates the preset files without wiring the MCP client.
package ms365layout

import (
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/appdata"
)

// Root derives the preset directory from the data root.
func Root(dataRoot string) string {
	clean := filepath.Clean(dataRoot)
	return filepath.Join(filepath.Dir(clean), filepath.Base(clean)+"-mcp", "ms365")
}

// AuthDir is the credential directory within the preset root.
func AuthDir(root string) string { return filepath.Join(root, "auth") }

// CredentialLocations is where the Microsoft 365 sign-in is kept (the MSAL
// token cache, its key and the selected account) for this data root and for
// the platform default data root.
func CredentialLocations(dataRoot string) []string {
	var out []string
	for _, root := range []string{dataRoot, defaultDataRoot()} {
		if root == "" || !filepath.IsAbs(root) {
			continue
		}
		dir := AuthDir(Root(root))
		if len(out) == 0 || out[0] != dir {
			out = append(out, dir)
		}
	}
	return out
}

func defaultDataRoot() string {
	root, err := appdata.DefaultRoot()
	if err != nil {
		return ""
	}
	return root
}
