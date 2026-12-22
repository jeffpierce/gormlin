package credentialpaths

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ms365layout"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Classes of a project folder Project mode does not write in, for the logs.
const (
	ReadOnlyProgramFolder = "gormlin_program_folder"
	ReadOnlyHomeFolder    = "home_folder"
	ReadOnlyTempFolder    = "temporary_folder"
	ReadOnlySearchPath    = "program_search_path"
	ReadOnlyHostProgram   = "host_program"
	ReadOnlyUserConfig    = "user_configuration"
	ReadOnlyGitUnknown    = "git_configuration_unknown"
	ReadOnlyUnknown       = "home_folder_unknown"
)

// ReadOnlyPrefix starts every ProjectReadOnly message.
const ReadOnlyPrefix = "Project mode does not write in "

// HostProgram is a program Gormlin starts outside the sandbox: Name is what a
// person calls it, Path a file or folder it runs from.
type HostProgram struct {
	Name, Path string
	// Shown stands for a Path that is not to be shown or logged.
	Shown string
	// Ways is what else the person can do; empty means moving the program.
	Ways string
}

// ProjectReadOnly says why nothing in the project folder root may be written in
// Project mode, or returns nil for an ordinary project. Some folders hold files
// that Gormlin or the person's own system later runs outside the sandbox, so
// writing there would be a way out of it. Folders are compared by identity:
// links, junctions, 8.3 names and letter case make no difference. root must
// exist. Gormlin's commands, its file tools and Codex turns all ask here.
func ProjectReadOnly(root string, sources Sources) *seam.ProjectReadOnly {
	places := newFolders()
	home, err := os.UserHomeDir()
	if err != nil {
		return readOnly(ReadOnlyUnknown, root, "could not be told apart from your home folder ("+err.Error()+")")
	}
	if places.covers(root, home) {
		if places.covers(home, root) {
			return readOnly(ReadOnlyHomeFolder, root, "is your home folder, where your shell, your sign-in and other programs keep files they run")
		}
		return readOnly(ReadOnlyHomeFolder, root, "contains your home folder ("+home+"), where your shell, your sign-in and other programs keep files they run")
	}
	for _, own := range gormlinFolders(sources) {
		switch {
		case places.covers(own.path, root) && places.covers(root, own.path):
			return readOnly(ReadOnlyProgramFolder, root, "is "+own.words)
		case places.covers(root, own.path):
			return readOnly(ReadOnlyProgramFolder, root, "contains "+own.words+" ("+own.path+")")
		case !own.outerOnly && places.covers(own.path, root):
			return readOnly(ReadOnlyProgramFolder, root, "is inside "+own.words+" ("+own.path+")")
		}
	}
	for _, temp := range []string{os.TempDir(), os.Getenv("GORMLIN_WORKER_TEMP")} {
		if filepath.IsAbs(temp) && places.covers(root, temp) {
			return readOnly(ReadOnlyTempFolder, root, "holds the temporary folder ("+temp+") Gormlin uses for the programs it starts")
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) && places.covers(root, dir) {
			return readOnly(ReadOnlySearchPath, root, "holds "+dir+", which is on Gormlin's PATH, so a command could replace a program Gormlin starts")
		}
	}
	for _, program := range hostPrograms(sources) {
		if places.covers(root, program.Path) {
			why := readOnly(ReadOnlyHostProgram, root, "holds "+program.Name+" ("+cmp.Or(program.Shown, program.Path)+"), which Gormlin starts outside the sandbox")
			why.Message += " Another way: " + cmp.Or(program.Ways, "move "+program.Name+" out of this folder.")
			return why
		}
	}
	return places.userConfiguration(root, home, sources)
}

func readOnly(class, root, why string) *seam.ProjectReadOnly {
	return &seam.ProjectReadOnly{Class: class, Message: ReadOnlyPrefix + `"` + root + `": this chat's folder ` + why +
		". The exec tool is refused there and the file tools only read. To go on, ask the person to give this chat a project folder (right-click the chat's tab, then Repository… and Choose repository), or to set the access chip by the message box, which now reads Project, to Full access."}
}

type ownFolder struct {
	path, words string
	// outerOnly: a project inside it is an ordinary one.
	outerOnly bool
}

// gormlinFolders hold the programs Gormlin is made of and those it installs
// for itself, whether or not they exist yet.
func gormlinFolders(sources Sources) []ownFolder {
	var out []ownFolder
	if dir := programFolder(sources.ProgramDir); dir != "" {
		const words = "Gormlin's own program folder, whose files run when Gormlin next starts"
		home, _ := os.UserHomeDir()
		// Gormlin's program lying loose in the home folder does not make every
		// project there part of Gormlin; its browser folder still is.
		loose := home != "" && newFolders().covers(dir, home)
		out = append(out, ownFolder{dir, words, loose}, ownFolder{filepath.Join(dir, "cef"), words, false})
	}
	if cache, err := os.UserCacheDir(); err == nil {
		out = append(out, ownFolder{filepath.Join(cache, "gormlin-runtimes"), "the folder of the programs Gormlin installs for itself", false})
	}
	if filepath.IsAbs(sources.DataRoot) {
		out = append(out, ownFolder{ms365layout.Root(sources.DataRoot), "the folder of Gormlin's Microsoft 365 server", false})
	}
	return out
}

// programFolder is where the running Gormlin lies: on macOS the whole
// application bundle, elsewhere the folder of the program file.
func programFolder(dir string) string {
	if dir == "" {
		self, err := os.Executable()
		if err != nil {
			return ""
		}
		if real, err := filepath.EvalSymlinks(self); err == nil {
			self = real
		}
		dir = filepath.Dir(self)
	}
	if runtime.GOOS == "darwin" {
		for outer := dir; filepath.Dir(outer) != outer; outer = filepath.Dir(outer) {
			if strings.EqualFold(filepath.Ext(outer), ".app") {
				dir = outer
			}
		}
	}
	return dir
}

// hostPrograms are the configured programs and those Gormlin starts by name.
// A folder on PATH can hold a link that leads into the project.
func hostPrograms(sources Sources) []HostProgram {
	var out []HostProgram
	if sources.HostPrograms != nil {
		out = sources.HostPrograms()
	}
	for _, name := range []string{"git", "node", "npm"} {
		if path, err := exec.LookPath(name); err == nil {
			out = append(out, HostProgram{Name: name, Path: path})
		}
	}
	return out
}

// folders remembers what one decision has looked at: most paths share their
// upper folders.
type folders struct {
	stats map[string]fs.FileInfo
	links map[string]string // where a link leads; empty for any other entry
}

func newFolders() folders { return folders{map[string]fs.FileInfo{}, map[string]string{}} }

func (f folders) stat(path string) (fs.FileInfo, error) {
	info, seen := f.stats[path]
	if !seen {
		info, _ = os.Stat(path)
		f.stats[path] = info
	}
	if info == nil {
		return nil, errors.New("not there")
	}
	return info, nil
}

// covers reports that path is outer or lies in it, by its name, by where its
// links lead, or by a place on the way there: a link inside the project can be
// replaced there.
func (f folders) covers(outer, path string) bool {
	if pathid.IsNetworkPath(path) && !pathid.IsNetworkPath(outer) {
		return false // a share is not in a local folder, and asking it can take long
	}
	if _, err := f.stat(outer); err != nil {
		if _, err := f.stat(path); err == nil {
			return false // what exists is not in a folder that does not
		}
	}
	for range 40 { // as many links as a system follows
		if pathid.CoversWith(outer, path, f.stat) {
			return true
		}
		next := f.follow(path)
		if next == "" || pathid.IsNetworkPath(next) {
			return false
		}
		path = next
	}
	return false
}

// follow is path with the first link on it replaced by where that leads, or
// empty when no part of it is a link.
func (f folders) follow(path string) string {
	path = filepath.Clean(path)
	current := filepath.VolumeName(path) + string(filepath.Separator)
	parts := strings.Split(strings.TrimPrefix(path, current), string(filepath.Separator))
	for i, part := range parts {
		entry := filepath.Join(current, part)
		target, seen := f.links[entry]
		if !seen {
			target, _ = os.Readlink(entry)
			f.links[entry] = target
		}
		if target != "" {
			if !filepath.IsAbs(target) {
				target = filepath.Join(current, target)
			}
			return filepath.Join(append([]string{target}, parts[i+1:]...)...)
		}
		current = entry
	}
	return ""
}
