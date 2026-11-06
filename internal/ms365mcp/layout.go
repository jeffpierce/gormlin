package ms365mcp

import (
	"os"
	"path/filepath"
)

// Layout is where the preset keeps its files. Everything lives beside the data
// root, never inside it, because a sandboxed stdio child cannot read the data
// root and the server must reach its own install and token cache.
type Layout struct {
	Root     string // <data root>-mcp/ms365
	Pkg      string // npm project: package.json, lockfile, node_modules
	AuthDir  string // MSAL token cache, its key file and the selected account
	Settings string // non-secret app registration ids
}

// NewLayout derives the layout from the data root.
func NewLayout(dataRoot string) Layout {
	clean := filepath.Clean(dataRoot)
	root := filepath.Join(filepath.Dir(clean), filepath.Base(clean)+"-mcp", "ms365")
	return Layout{Root: root, Pkg: filepath.Join(root, "pkg"), AuthDir: filepath.Join(root, "auth"), Settings: filepath.Join(root, "settings.json")}
}

// Entry is the server's script, run by node.
func (l Layout) Entry() string {
	return filepath.Join(l.Pkg, "node_modules", "@softeria", "ms-365-mcp-server", "dist", "index.js")
}

func (l Layout) TokenCache() string { return filepath.Join(l.AuthDir, ".token-cache.json") }
func (l Layout) SelectedAccount() string {
	return filepath.Join(l.AuthDir, ".selected-account.json")
}

func (l Layout) ensure() error {
	for _, dir := range []string{l.Root, l.Pkg, l.AuthDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}
