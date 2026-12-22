package credentialpaths

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostgit"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// userPlace is a file or folder that a program the host starts reads from the
// user's own configuration. A sandboxed command that writes there decides what
// that program does outside the sandbox.
type userPlace struct {
	path, what, reader string
	// except is a folder in path whose projects are ordinary ones.
	except string
}

// userConfiguration refuses a project that holds, or lies in, such a place,
// whether or not the place exists yet.
func (f folders) userConfiguration(root, home string, sources Sources) *seam.ProjectReadOnly {
	refuse := func(place userPlace) *seam.ProjectReadOnly {
		how := "holds "
		if f.covers(place.path, root) {
			how = "is inside "
			if f.covers(root, place.path) {
				how = "is "
			}
		} else if !f.covers(root, place.path) {
			return nil
		}
		if how == "is inside " && place.except != "" && f.covers(place.except, root) {
			return nil
		}
		return readOnly(ReadOnlyUserConfig, root, how+place.what+" ("+place.path+"), which "+place.reader+" reads when it runs outside the sandbox")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	places, err := hostgit.UserPlaces(ctx)
	if err != nil {
		why := readOnly(ReadOnlyGitUnknown, root, "could not be checked against your own Git configuration, which Git reads when it runs outside the sandbox ("+err.Error()+")")
		why.Message += " Another way: correct that Git configuration; Project mode works again at once."
		return why
	}
	for _, place := range places {
		if why := refuse(userPlace{path: place.Path, what: place.What, reader: "Git"}); why != nil {
			return why
		}
	}
	for _, place := range userPlaces(home, sources) {
		if why := refuse(place); why != nil {
			return why
		}
	}
	return nil
}

// userPlaces is every such place but git's, which git itself names. Only what
// these programs read at their start or take code from is here. Every
// platform's places are listed on every platform.
func userPlaces(home string, sources Sources) []userPlace {
	var out []userPlace
	add := func(reader, what, except string, paths ...string) {
		for _, path := range paths {
			if filepath.IsAbs(path) {
				out = append(out, userPlace{path: filepath.Clean(path), what: what, reader: reader, except: except})
			}
		}
	}
	// below joins each name to each of the folders that are set.
	below := func(bases []string, names ...string) []string {
		var paths []string
		for _, base := range bases {
			for _, name := range names {
				if base != "" {
					paths = append(paths, filepath.Join(base, name))
				}
			}
		}
		return paths
	}
	at := []string{home}
	config := append(envPaths("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	data := append(envPaths("XDG_DATA_HOME"), filepath.Join(home, ".local/share"))
	cache := append(envPaths("XDG_CACHE_HOME"), filepath.Join(home, ".cache"))
	roaming := append(envPaths("APPDATA"), below(at, "AppData/Roaming", "Library/Application Support")...)
	local := append(envPaths("LOCALAPPDATA"), below(at, "AppData/Local", "Library/Caches")...)

	// npm, npx and node: an MCP server started with npx, and Gormlin's own
	// Microsoft 365 server.
	settings, packages := npmPlaces(home, roaming)
	add("npm", "npm's settings", "", settings...)
	add("npm", "a folder npm and npx run programs from", "", slices.Concat(packages, below(at, ".npm"), below(local, "npm-cache"))...)
	add("Node.js", "a folder Node.js loads modules from", "", slices.Concat(below(at, ".node_modules", ".node_libraries", "node_modules"), envPaths("NODE_PATH"))...)
	add("a Node.js version manager", "a folder node and npm run from", "", slices.Concat(below(at, ".volta", ".asdf"), below(data, "mise"), below(config, "mise"),
		below(local, "Volta", "mise", "node/corepack"), below(cache, "node/corepack"), envPaths("VOLTA_HOME", "ASDF_DATA_DIR", "MISE_DATA_DIR"))...)
	// Python and uv: an MCP server started with python or uvx.
	add("Python", "a folder Python loads modules from", "", slices.Concat(below(at, ".local/lib", "Library/Python"), below(roaming, "Python"), envPaths("PYTHONPATH", "PYTHONUSERBASE"))...)
	add("uv", "a folder of uv's settings and programs", "", slices.Concat(below(config, "uv"), below(data, "uv"), below(cache, "uv"), below(roaming, "uv"), below(local, "uv"), envPaths("UV_CACHE_DIR", "UV_TOOL_DIR"))...)
	// PowerShell loads its settings and modules from here with -NoProfile too.
	add("PowerShell", "the folder of your PowerShell settings and modules", "", slices.Concat(below([]string{documentsFolder(), filepath.Join(home, "Documents")}, "PowerShell", "WindowsPowerShell"),
		below(config, "powershell"), below(data, "powershell"))...)
	// A login shell: Gormlin's start on macOS, and Codex for its commands.
	add("your shell", "a file your shell runs when it starts", "", slices.Concat(below(append(envPaths("ZDOTDIR"), home), ".zshenv", ".zprofile", ".zshrc", ".zlogin"),
		below(at, ".profile", ".bash_profile", ".bash_login", ".bashrc"), below(config, "fish"), envPaths("BASH_ENV", "ENV"))...)
	for _, dir := range slices.Concat([]string{sources.CodexHome}, envPaths("CODEX_HOME"), below(at, ".codex")) {
		add("Codex", "the folder of Codex's settings, skills and hooks", filepath.Join(dir, "worktrees"), dir)
	}
	add("Codex", "the folder of Codex's skills", "", below(at, ".agents")...)
	for _, dir := range append(envPaths("CLAUDE_CONFIG_DIR"), below(at, ".claude")...) {
		add("Claude Code", "the folder of Claude Code's settings, plugins and hooks", filepath.Join(dir, "worktrees"), dir)
	}
	add("Claude Code", "Claude Code's settings file", "", below(at, ".claude.json")...)
	// An editor Gormlin opens a file in.
	editors := []string{"Code", "Code - Insiders", "VSCodium", "Cursor", "Windsurf", "Sublime Text", "sublime-text", "JetBrains", "Zed", "zed", "Notepad++", "nvim", "nvim-data", "emacs"}
	add("your editor", "a folder of your editor's settings or extensions", "", slices.Concat(below(at, ".vscode", ".vscode-insiders", ".vscode-oss", ".cursor", ".windsurf", ".vim", "vimfiles", ".vimrc", "_vimrc", ".emacs", ".emacs.d"),
		below(config, editors...), below(roaming, editors...), below(local, editors...), below(data, "nvim", "JetBrains"))...)
	// xdg-open, for a file, a folder or a web address on Linux.
	add("the system's file opener", "the list of programs that open your files", "", slices.Concat(below(data, "applications"), below(config, "mimeapps.list"))...)
	add("Podman", "the folder of Podman's settings", "", below(config, "containers")...)
	add("sqlite3", "sqlite3's settings", "", slices.Concat(below(at, ".sqliterc"), below(config, "sqlite3"))...)
	return out
}

var npmSetting = regexp.MustCompile(`(?m)^\s*(userconfig|globalconfig|prefix|cache|script-shell|node-options)\s*=\s*(.*?)\s*$`)

// npmPlaces are npm's settings files and the folders it runs programs from:
// where it looks by itself, and what the environment and those files name.
func npmPlaces(home string, roaming []string) (settings, packages []string) {
	setting := func(path string) {
		if filepath.IsAbs(path) && !slices.Contains(settings, filepath.Clean(path)) {
			settings = append(settings, filepath.Clean(path))
		}
	}
	setting(filepath.Join(home, ".npmrc"))
	prefix := func(dir string) {
		setting(filepath.Join(dir, "etc", "npmrc"))
		packages = append(packages, filepath.Join(dir, "node_modules"), filepath.Join(dir, "lib", "node_modules"))
	}
	for _, dir := range roaming {
		prefix(filepath.Join(dir, "npm"))
	}
	for _, name := range []string{"node", "npm"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		prefix(filepath.Dir(path))
		prefix(filepath.Dir(filepath.Dir(path)))
		if real, err := filepath.EvalSymlinks(path); err == nil && name == "node" {
			prefix(filepath.Dir(filepath.Dir(real)))
		}
	}
	take := func(name, value string) {
		value = os.Expand(strings.Trim(value, `"'`), os.Getenv)
		if rest, inHome := strings.CutPrefix(value, "~/"); inHome {
			value = filepath.Join(home, rest)
		}
		switch name {
		case "userconfig", "globalconfig":
			setting(value)
		case "prefix":
			prefix(value)
		case "node-options":
			for _, word := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(` ="'`, r) }) {
				packages = append(packages, word)
			}
		default:
			packages = append(packages, value)
		}
	}
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if name, isNPM := strings.CutPrefix(strings.ToLower(name), "npm_config_"); isNPM && npmSetting.MatchString(strings.ReplaceAll(name, "_", "-")+"=") {
			take(strings.ReplaceAll(name, "_", "-"), value)
		}
	}
	for at := 0; at < len(settings); at++ {
		if raw, err := os.ReadFile(settings[at]); err == nil {
			for _, found := range npmSetting.FindAllStringSubmatch(string(raw), -1) {
				take(found[1], found[2])
			}
		}
	}
	return settings, packages
}
