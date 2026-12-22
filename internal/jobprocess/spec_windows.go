//go:build windows

package jobprocess

import (
	"errors"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

type preparedSpec struct {
	app, command, dir *uint16
	env               []uint16
	// name is the resolved executable's file name, the only part of the
	// command line that diagnostics carry.
	name string
	// desktopPolicy is the root's desktop-app policy (rootDesktopPolicy);
	// zero means BREAKAWAY_DISABLE_PROCESS_TREE.
	desktopPolicy uint32
	// environment is the process security environment of a Project command.
	environment windows.Handle
}

func prepareSpec(spec seam.JobProcessSpec) (preparedSpec, error) {
	var result preparedSpec
	// This constructs only Go's resolution/environment view; Cmd.Start is never used.
	cmd := exec.Command(spec.Executable, spec.Args...)
	cmd.Dir, cmd.Env = spec.Workdir, spec.Env
	if cmd.Err != nil {
		return result, failure("executable_resolution", cmd.Err)
	}
	for _, entry := range spec.Env {
		if strings.ContainsRune(entry, 0) {
			return result, failure("environment", errors.New("environment contains NUL"))
		}
	}
	path := cmd.Path
	if spec.Workdir != "" && !filepath.IsAbs(path) {
		var err error
		path, err = executableInDir(spec.Workdir, path)
		if err != nil {
			return result, failure("executable_resolution", err)
		}
	}
	// Resolve an explicit path's optional extension using the installed Go rules.
	resolved, err := exec.LookPath(path)
	if err != nil {
		return result, failure("executable_resolution", err)
	}
	result.app, err = windows.UTF16PtrFromString(resolved)
	if err != nil {
		return result, failure("executable_encoding", err)
	}
	result.name = filepath.Base(resolved)
	commandLine := spec.WindowsCommandLine
	if commandLine == "" {
		commandLine = windows.ComposeCommandLine(cmd.Args)
	}
	result.command, err = windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return result, failure("argv_encoding", err)
	}
	if spec.Workdir != "" {
		result.dir, err = windows.UTF16PtrFromString(spec.Workdir)
		if err != nil {
			return result, failure("workdir_encoding", err)
		}
	}
	// Cmd.Environ applies Windows last-key-wins and the required SystemRoot entry.
	env := cmd.Environ()
	sort.SliceStable(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	for _, entry := range env {
		if strings.ContainsRune(entry, 0) {
			return result, failure("environment", errors.New("environment contains NUL"))
		}
		result.env = append(result.env, utf16.Encode([]rune(entry))...)
		result.env = append(result.env, 0)
	}
	result.env = append(result.env, 0)
	if len(result.env) == 1 {
		result.env = append(result.env, 0)
	}
	return result, nil
}

// Match Go's Windows relative executable/workdir join, including drive-relative
// and root-relative paths. All resolution is complete before CreateProcess.
func executableInDir(dir, path string) (string, error) {
	dir, err := windows.FullPath(dir)
	if err != nil {
		return "", err
	}
	volume := filepath.VolumeName(path)
	if volume != "" {
		if strings.EqualFold(volume, filepath.VolumeName(dir)) {
			return windows.FullPath(filepath.Join(dir, strings.TrimPrefix(path, volume)))
		}
		return windows.FullPath(path)
	}
	if strings.HasPrefix(path, `\`) || strings.HasPrefix(path, "/") {
		return windows.FullPath(filepath.VolumeName(dir) + path)
	}
	return windows.FullPath(filepath.Join(dir, path))
}
