package codex

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// launchedFiles is implemented by every transport that owns a real Codex.
type launchedFiles interface{ LaunchedFiles() ([]string, error) }

var _, _ launchedFiles = (*managedbroker.Participant)(nil), (*managedprocess.Process)(nil)

func (t *managedTransport) LaunchedFiles() ([]string, error) { return launchedFilesOf(t.process) }

func (r managedCompactionReader) LaunchedFiles() ([]string, error) { return launchedFilesOf(r.process) }

func launchedFilesOf(source any) ([]string, error) {
	if process, ok := source.(launchedFiles); ok {
		return process.LaunchedFiles()
	}
	return nil, errors.New("the Codex connection does not report its files")
}

// systemFolders are what the ":minimal" rule of Codex on Linux already opens.
var systemFolders = []string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/nix/store"}

// grantSelfStart lets Codex start itself again inside its Linux sandbox, which
// it does for every command. The files come from the running process, seen
// before its first turn, so no command had a say in them. Each is granted
// alone: what lies beside it, Codex's own home included, stays closed.
func (p *projectThreadPolicy) grantSelfStart(filesystem map[string]any, transport Transport) *seam.TypedError {
	if runtime.GOOS != "linux" {
		return nil
	}
	files, err := launchedFilesOf(transport)
	if err != nil {
		p.log.Warn("Codex Project self-start files unknown", "cause", err.Error())
		return p.refuse("preflight", "codex_files_unknown", "Gormlin could not see which file Codex runs from, and Codex must read it to start a Project command. Restart Gormlin and try again, or use Full mode.")
	}
	return p.grantFiles(filesystem, files)
}

func (p *projectThreadPolicy) grantFiles(filesystem map[string]any, files []string) *seam.TypedError {
	for _, file := range files {
		if slices.ContainsFunc(systemFolders, func(folder string) bool { return pathWithin(file, folder) }) {
			continue
		}
		if pathWithin(file, p.boundary.Root) {
			continue // the project's own rule covers it, and a command can change what is there
		}
		for _, denied := range p.boundary.Denied {
			if pathWithin(file, denied.Path) {
				return p.refuse("preflight", "codex_in_protected_location", "Codex is installed at "+file+", inside a location Project mode keeps closed ("+denied.Class+"). Install Codex in another folder and select it in Admin, or use Full mode.")
			}
		}
		real, err := filepath.EvalSymlinks(file)
		if err == nil && real != file {
			err = errors.New("a link now stands in its place")
		}
		if info, statErr := os.Lstat(file); err == nil && (statErr != nil || !info.Mode().IsRegular()) {
			err = errors.New("it is no longer a file")
		}
		if err != nil {
			p.log.Warn("Codex Project self-start file changed", "path", file, "cause", err.Error())
			return p.refuse("preflight", "codex_files_changed", "Codex was moved, updated or removed while it was running: "+file+" is not there any more. Restart Gormlin to use Project mode with the new copy.")
		}
		if !utf8.ValidString(file) || !literalCodexPath(file) {
			return p.refuse("preflight", "codex_path_unusable", "Codex is installed at "+file+". Its own permission rules read *, ?, [ and ] as patterns, so it could not start a Project command from there. Install it in a folder without those characters, or use Full mode.")
		}
		filesystem[file] = "read"
		p.selfStart = append(p.selfStart, file)
	}
	return nil
}

func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
