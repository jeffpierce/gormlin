// Package runnerfiles tells which files and folders a command line makes a
// known runner (node, python, uv, npm and the like) run code from, as opposed
// to the paths the started program only receives as data.
package runnerfiles

import (
	"path/filepath"
	"slices"
	"strings"
)

// runner says how one program reads its command line.
type runner struct {
	// words come before the program: subcommands such as run.
	words []string
	// code options are followed by a file or folder that is run or loaded.
	code []string
	// dir options are followed by the folder everything after is taken from.
	dir []string
	// data options are followed by a value that names nothing to run.
	data []string
	// file options are followed by the program itself; the rest is its data.
	file []string
	// last options end the line: source text or a module name follows.
	last []string
	// nested runners start another command: the first plain argument.
	nested bool
	// shell runners are given a whole command line after -c or its like.
	shell bool
	// noProgram runners take no file as their first plain argument.
	noProgram bool
}

var node = runner{code: []string{"-r", "--require", "--import", "--loader", "--experimental-loader", "--env-file", "--env-file-if-exists"},
	data: []string{"-C", "--conditions", "--input-type", "--title", "--stack-trace-limit"}, last: []string{"-e", "--eval", "-p", "--print", "--run"}}

var npm = runner{words: []string{"run", "run-script", "exec", "x", "dlx"}, dir: []string{"--prefix", "-C", "--dir", "--cwd"},
	code: []string{"-p", "--package"}, data: []string{"-w", "--workspace", "-F", "--filter"}, last: []string{"-c", "--call"}}

var uvTool = runner{dir: []string{"--directory"}, code: []string{"--project", "--from", "--with", "--with-editable", "--with-requirements", "--env-file", "--config-file"},
	data: []string{"-p", "--python", "--index", "--index-url", "--default-index", "--extra-index-url", "--extra", "--group", "--cache-dir"}}

var (
	shell   = runner{shell: true, code: []string{"--rcfile", "--init-file"}, data: []string{"-o"}}
	windows = runner{shell: true, file: []string{"-file", "-f"}, data: []string{"-executionpolicy", "-ep", "-ex", "-version", "-windowstyle", "-w"}}
)

var runners = map[string]runner{
	"node": node, "nodejs": node,
	"tsx": withWords(node, "watch"), "ts-node": node, "nodemon": node,
	"deno": {words: []string{"run", "serve", "task", "x"}, dir: []string{"--cwd"}, code: []string{"-c", "--config", "--import-map", "--preload", "--env-file"}, last: []string{"eval"}},
	"bun":  {words: []string{"run", "x"}, dir: []string{"--cwd"}, code: []string{"-r", "--preload", "--env-file", "-c", "--config"}, last: []string{"-e", "--eval"}},
	"bunx": npm, "npm": npm, "npx": npm, "pnpm": npm, "pnpx": npm, "yarn": npm,
	"python": {data: []string{"-W", "-X", "--check-hash-based-pycs"}, last: []string{"-c", "-m"}},
	"py":     {data: []string{"-W", "-X"}, last: []string{"-c", "-m"}},
	"uv":     {words: []string{"run", "tool"}, dir: uvTool.dir, code: uvTool.code, data: uvTool.data, last: []string{"-m", "--module"}, nested: true},
	"uvx":    uvTool,
	"pipx":   {words: []string{"run"}, code: []string{"--spec"}, data: []string{"--python"}},
	"poetry": {words: []string{"run"}, dir: []string{"-C", "--directory", "-P", "--project"}, nested: true},
	"go": {words: []string{"run", "tool"}, dir: []string{"-C"}, code: []string{"-modfile", "-overlay", "-exec", "-toolexec"},
		data: []string{"-tags", "-ldflags", "-gcflags", "-mod", "-p", "-o", "-pgo", "-coverpkg"}},
	"cargo":  {words: []string{"run"}, dir: []string{"-C"}, code: []string{"--manifest-path", "--config"}, noProgram: true},
	"dotnet": {words: []string{"run", "exec"}, code: []string{"--project", "-p", "--depsfile", "--runtimeconfig", "--additionalprobingpath"}},
	"java":   {code: []string{"-cp", "-classpath", "--class-path", "-p", "--module-path"}, file: []string{"-jar"}, last: []string{"-m", "--module"}},
	"ruby":   {code: []string{"-I", "-r"}, dir: []string{"-C"}, last: []string{"-e"}},
	"perl":   {code: []string{"-I"}, last: []string{"-e", "-E"}},
	"php":    {code: []string{"-c"}, file: []string{"-f"}, data: []string{"-d"}, last: []string{"-r"}},
	"exec":   {nested: true},
	"env":    {dir: []string{"-C", "--chdir"}, data: []string{"-u", "--unset"}, nested: true},
	"sh":     shell, "bash": shell, "zsh": shell, "dash": shell, "cmd": shell, "pwsh": windows, "powershell": windows,
}

func withWords(r runner, words ...string) runner { r.words = words; return r }

// Files are the paths command runs code from when it starts in dir with args.
// For a program that is no known runner there are none.
func Files(dir, command string, args []string) []string {
	return files(dir, command, args, 0)
}

func files(dir, command string, args []string, depth int) []string {
	name := programName(command)
	r, known := runners[name]
	if !known || depth > 8 {
		return nil
	}
	folds := name == "cmd" || name == "pwsh" || name == "powershell" // Windows shells ignore case and join their arguments
	var out []string
	nested := func(command []string) []string {
		if strings.ContainsAny(command[0], `/\`) || strings.EqualFold(filepath.Ext(command[0]), ".py") {
			out = append(out, Against(dir, command[0])) // a bare name is looked up on PATH
		}
		out = append(out, files(dir, command[0], command[1:], depth+1)...)
		return out
	}
	plainOnly := false
	for i := 0; i < len(args); i++ {
		option, value, joined := strings.Cut(args[i], "=")
		if folds {
			option = strings.ToLower(option)
		}
		next := func() string {
			if !joined && i+1 < len(args) {
				i++
				value = args[i]
			}
			return value
		}
		isOption := !plainOnly && (strings.HasPrefix(option, "-") && option != "-" || name == "cmd" && strings.HasPrefix(option, "/"))
		switch {
		case !plainOnly && args[i] == "--":
			plainOnly = true
		case isOption && r.shell && commandOption(option, folds):
			for _, words := range shellCommands(args[i+1:], folds) {
				if to, moves := changesFolder(words); moves {
					dir = Against(dir, to)
					out = append(out, dir)
				} else {
					nested(words)
				}
			}
			return out
		case isOption && slices.Contains(r.last, option):
			return out
		case isOption && slices.Contains(r.file, option):
			return append(out, Against(dir, next()))
		case isOption && slices.Contains(r.dir, option):
			dir = Against(dir, next())
			out = append(out, dir)
		case isOption && slices.Contains(r.code, option):
			for _, path := range filepath.SplitList(next()) {
				out = append(out, Against(dir, path))
			}
		case isOption && slices.Contains(r.data, option):
			next()
		case isOption:
		case name == "env" && joined: // NAME=value before the command
		case !plainOnly && slices.Contains(r.words, args[i]):
			if args[i] == "run" {
				r.words = nil
				r.noProgram = r.noProgram || name == "dotnet" // the folder, or --project, says what runs
			}
		case r.nested:
			return nested(args[i:])
		case r.noProgram:
			return out
		default:
			return append(out, Against(dir, args[i]))
		}
	}
	return out
}

// commandOption reports the shell option a command line follows: /c for cmd,
// -Command for PowerShell, and -c among other letters for the rest.
func commandOption(option string, windows bool) bool {
	if windows {
		return option == "/c" || option == "/k" || option == "-c" || option == "-command"
	}
	return !strings.HasPrefix(option, "--") && strings.HasSuffix(option, "c")
}

// Against is path taken from dir when it is relative.
func Against(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// programName is the name a runner is known by: no folder, no Windows
// extension, no version (python3.12).
func programName(command string) string {
	name := command[strings.LastIndexAny(command, `/\`)+1:]
	name = strings.ToLower(name)
	switch filepath.Ext(name) {
	case ".exe", ".cmd", ".bat", ".ps1":
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	if version := strings.TrimRight(name, "0123456789."); version == "python" || version == "pythonw" || version == "pypy" {
		return "python"
	}
	return name
}
