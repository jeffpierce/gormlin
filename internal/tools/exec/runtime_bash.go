package exec

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// probeBash prefers Git for Windows' bash.exe over any other bash on PATH,
// excluding %SystemRoot%\System32\bash.exe -- WSL's launcher shim, not a
// real POSIX shell, which would otherwise silently turn "bash" into WSL.
func probeBash() (path, probeDesc string, ok bool) {
	var tried []string

	// git --exec-path: .../<root>/mingw64/libexec/git-core -> <root>/bin/bash.exe.
	if out, err := outputProbe(gitExecPathCommand()); err == nil {
		if execPath := strings.TrimSpace(string(out)); execPath != "" {
			root := filepath.Dir(filepath.Dir(filepath.Dir(execPath)))
			candidate := filepath.Join(root, "bin", "bash.exe")
			tried = append(tried, candidate)
			if fileExists(candidate) {
				return candidate, "", true
			}
		}
	} else {
		tried = append(tried, "git --exec-path failed: "+err.Error())
	}

	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidate := filepath.Join(pf, "Git", "bin", "bash.exe")
		tried = append(tried, candidate)
		if fileExists(candidate) {
			return candidate, "", true
		}
	}

	system32 := ""
	if sysroot := os.Getenv("SystemRoot"); sysroot != "" {
		system32 = filepath.Clean(filepath.Join(sysroot, "System32"))
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, "bash.exe")
		if system32 != "" && strings.EqualFold(filepath.Clean(dir), system32) {
			tried = append(tried, candidate+" (skipped: System32 is the WSL bash.exe shim)")
			continue
		}
		if fileExists(candidate) {
			return candidate, "", true
		}
		tried = append(tried, candidate)
	}

	return "", "bash.exe not found via git --exec-path, %ProgramFiles%\\Git\\bin, or PATH excluding System32; tried: " +
		strings.Join(tried, "; "), false
}

func gitExecPathCommand() *procspawn.Cmd {
	cmd := procspawn.Command("git", "--exec-path")
	cmd.Env = buildEnv(nil, os.Environ(), "windows")
	return cmd
}
