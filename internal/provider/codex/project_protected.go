package codex

import (
	"errors"
	"runtime"
	"sync"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// closeProtected adds the refusals to the profile. Codex too closes a place by
// its path, so the folders above one in the project have to stay where they
// are. On macOS its own profile keeps them. On Linux a rule of their own makes
// them mount points, which cannot be renamed; Codex does that itself only in
// newer versions. On Windows Gormlin holds them open.
func (p *projectThreadPolicy) closeProtected(filesystem map[string]any, transport Transport, writable bool) *seam.TypedError {
	root := p.boundary.Root
	// Codex closes a place by its path as well, so a file with another name
	// would stay open there (sandbox/project_links.go).
	var links *sandbox.LinkRefusal
	if err := sandbox.RefuseOtherNames(p.log, p.boundary.Denied, p.boundary.NoWrite, sandbox.Reach{Write: []string{root}, Added: p.added,
		Programs: append(sandbox.ProgramFolders(), systemFolders...)}); errors.As(err, &links) {
		return p.refuse("preflight", links.Cause, links.Message+".")
	} else if err != nil {
		return p.refuse("preflight", "protected_file_names_unproven", "Gormlin could not check whether a protected file has another name (a hard link) a command could read: "+err.Error())
	}
	var keep []string
	for _, path := range p.boundary.NoWrite {
		if path == root {
			continue // the whole project is read-only already
		}
		if !utf8.ValidString(path) || !literalCodexPath(path) {
			return p.refusePattern(path)
		}
		keep = append(keep, sandbox.FoldersAbove(root, path)...)
		filesystem[path] = "read"
	}
	for _, denied := range p.boundary.Denied {
		if !utf8.ValidString(denied.Path) || !literalCodexPath(denied.Path) {
			if !p.inReach(denied.Path) {
				continue // the ":root" rule closes it
			}
			return p.refusePattern(denied.Path)
		}
		filesystem[denied.Path] = "deny"
		if pathWithin(denied.Path, root) {
			keep = append(keep, sandbox.FoldersAbove(root, denied.Path)...)
			if runtime.GOOS != "linux" {
				// Codex on Linux closes the first missing folder by itself.
				filesystem[sandbox.FirstMissing(denied.Path)] = "deny"
			}
		}
	}
	if !writable {
		return nil
	}
	if runtime.GOOS == "windows" {
		return p.holdFolders(keep, transport)
	}
	for _, folder := range keep {
		if _, ruled := filesystem[folder]; !ruled && runtime.GOOS == "linux" && literalCodexPath(folder) {
			filesystem[folder] = "write"
		}
	}
	return nil
}

// inReach reports that a rule of the profile other than a refusal opens path.
func (p *projectThreadPolicy) inReach(path string) bool {
	for _, folder := range append(append([]string{p.boundary.Root}, p.added...), systemFolders...) {
		if pathWithin(path, folder) {
			return true
		}
	}
	return false
}

func (p *projectThreadPolicy) refusePattern(path string) *seam.TypedError {
	return p.refuse("preflight", "protected_path_unusable", "Project mode has to keep "+path+" closed, but Codex reads *, ?, [ and ] in its permission rules as patterns, so its rule could miss that place. Rename the folder or move the protected file, or use Full mode.")
}

// codexEnd is implemented by every transport that owns a real Codex: the
// channel closes when that process, with all it started, has ended.
type codexEnd interface{ Ended() <-chan struct{} }

var _, _ codexEnd = (*managedbroker.Participant)(nil), (*managedprocess.Process)(nil)

func (t *managedTransport) Ended() <-chan struct{} { return endOf(t.process) }

func (r managedCompactionReader) Ended() <-chan struct{} { return endOf(r.process) }

func endOf(source any) <-chan struct{} {
	if process, ok := source.(codexEnd); ok {
		return process.Ended()
	}
	return nil
}

// codexHolds are the folders held for each running Codex. A command can go on
// after its turn, so a folder is let go only when Codex has ended.
var codexHolds = struct {
	sync.Mutex
	of map[<-chan struct{}]map[string]func()
}{of: map[<-chan struct{}]map[string]func(){}}

func (p *projectThreadPolicy) holdFolders(folders []string, transport Transport) *seam.TypedError {
	if len(folders) == 0 {
		return nil
	}
	refuse := func(err error) *seam.TypedError {
		p.log.Warn("Codex Project folders not held", "folders", folders, "cause", err.Error())
		return p.refuse("preflight", "protected_folders_not_held", "Gormlin could not keep the folders above a protected location in their place while Codex runs, so a command could rename them and read it. Close programs that use them and try again, or use Full mode. Cause: "+err.Error())
	}
	ended := endOf(transport)
	if ended == nil {
		return refuse(errors.New("the Codex connection does not report its end"))
	}
	codexHolds.Lock()
	defer codexHolds.Unlock()
	mine := codexHolds.of[ended]
	if mine == nil {
		mine = map[string]func(){}
		codexHolds.of[ended] = mine
		go func() {
			<-ended
			codexHolds.Lock()
			defer codexHolds.Unlock()
			for _, letGo := range mine {
				letGo()
			}
			delete(codexHolds.of, ended)
		}()
	}
	for _, folder := range folders {
		if mine[folder] != nil {
			continue
		}
		letGo, err := sandbox.HoldFolders([]string{folder})
		if err != nil {
			return refuse(err)
		}
		mine[folder] = letGo
	}
	p.log.Info("Codex Project folders held in place", "folders", folders, "effect", "commands cannot rename them until Codex ends")
	return nil
}
