// Package exec resolves the command RUNTIMES gormlin's exec tool dispatches
// through -- RUNTIMES, not "shells" (internal/shell is the unrelated GUI
// host). It replaces the earlier two-way powershell/sh dispatch.
// It resolves four named Windows runtimes (pwsh, cmd, bash, wsl) plus a
// single posix-sh runtime on non-Windows, and never silently substitutes
// one runtime for another.
package exec

import (
	"fmt"
	"log/slog"
	"os"
	osexec "os/exec"
	"runtime"
)

const moduleName = "tools.exec" // slog module for runtime observations

// ID names one of the four runtimes this package resolves. pwsh/cmd/bash/wsl
// only exist as concepts on Windows; elsewhere only ID Bash is populated
// (mapped to a posix sh, see resolveUnix).
type ID string

const (
	Pwsh ID = "pwsh"
	Cmd  ID = "cmd"
	Bash ID = "bash"
	WSL  ID = "wsl"
)

// Source records how a Runtime's Path was obtained.
type Source string

const (
	SourceConfig    Source = "config"
	SourcePathProbe Source = "path-probe"
)

// Runtime is one resolved command interpreter: where it lives, how it was
// found, and how to turn a command string into argv for os/exec.
type Runtime struct {
	ID     ID
	Path   string
	Source Source
	Argv   func(command string) []string
}

// Config carries operator overrides, keyed by runtime ID, from the shared
// tools.exec_runtimes.<id> configuration map.
type Config struct{ Overrides map[ID]string }

// ErrCodeRuntimeUnresolved is the typed code Table.Get returns for a runtime
// that never resolved. Callers must not substitute another runtime for it.
const ErrCodeRuntimeUnresolved = "ERR-TOOL-RUNTIME-UNRESOLVED"

// UnresolvedError is returned by Table.Get, naming the config key to fix.
type UnresolvedError struct{ ID, ConfigKey, Probe string }

func (e *UnresolvedError) Error() string {
	return fmt.Sprintf("%s: runtime %q unresolved (repair %s or install that runtime; no runtime substitution is performed); probe: %s",
		ErrCodeRuntimeUnresolved, e.ID, e.ConfigKey, e.Probe)
}

// ConfigOverrideError names an invalid configured runtime path and its key.
type ConfigOverrideError struct {
	ID, ConfigKey, Path string
	Err                 error
}

func (e *ConfigOverrideError) Error() string {
	return fmt.Sprintf("tools.exec: %s=%q (config key %s) is unavailable: %v", e.ID, e.Path, e.ConfigKey, e.Err)
}

func (e *ConfigOverrideError) Unwrap() error { return e.Err }

func configKey(id ID) string { return "tools.exec_runtimes." + string(id) }

// Table is the immutable result of one ResolveAll call: written once, read
// afterward, so concurrent Get/Default calls need no lock.
type Table struct {
	resolved   map[ID]Runtime
	unresolved map[ID]string
}

func newTable() Table { return Table{resolved: map[ID]Runtime{}, unresolved: map[ID]string{}} }

func (t Table) setResolved(id ID, r Runtime)      { t.resolved[id] = r }
func (t Table) setUnresolved(id ID, probe string) { t.unresolved[id] = probe }

// Get returns the resolved Runtime for id, or a typed UnresolvedError naming
// id's config key. It never substitutes a different runtime.
func (t Table) Get(id ID) (Runtime, error) {
	if r, ok := t.resolved[id]; ok {
		return r, nil
	}
	probe := t.unresolved[id]
	if probe == "" {
		probe = "not attempted"
	}
	return Runtime{}, &UnresolvedError{ID: string(id), ConfigKey: configKey(id), Probe: probe}
}

// Default returns pwsh on Windows or the sole posix-sh runtime (ID Bash)
// elsewhere; the zero Runtime if that default itself did not resolve.
func (t Table) Default() Runtime {
	id := ID(Pwsh)
	if runtime.GOOS != "windows" {
		id = Bash
	}
	r, err := t.Get(id)
	if err != nil {
		return Runtime{}
	}
	return r
}

// ResolveAll probes for all four named runtimes (Windows) or the single
// posix-sh runtime (elsewhere). Invalid configured paths become unresolved
// observations for their own runtime; they never abort construction of the
// remaining table.
func ResolveAll(cfg Config, log *slog.Logger) (Table, error) {
	if log == nil {
		log = slog.Default()
	}
	if runtime.GOOS != "windows" {
		return resolveUnix(cfg, log)
	}
	return resolveWindows(cfg, log)
}

type runtimeSpec struct {
	id    ID
	probe func() (path, probeDesc string, ok bool)
	argv  func(string) []string
}

func resolveWindows(cfg Config, log *slog.Logger) (Table, error) {
	t := newTable()
	specs := []runtimeSpec{
		{Pwsh, probePwsh, argvPwsh}, {Cmd, probeCmd, argvCmd},
		{Bash, probeBash, argvBash}, {WSL, probeWSL, argvWSL},
	}
	for _, s := range specs {
		if err := resolveOne(&t, log, cfg, s.id, s.probe, s.argv); err != nil {
			t.setUnresolved(s.id, err.Error())
			logRuntime(log, s.id, "", "", err.Error())
		}
	}
	return t, nil
}

// resolveUnix populates only ID Bash (posix sh); pwsh/cmd/wsl are recorded
// unresolved since those concepts do not exist off Windows. A saved override
// for one of them is named as unused.
func resolveUnix(cfg Config, log *slog.Logger) (Table, error) {
	t := newTable()
	for _, id := range []ID{Pwsh, Cmd, WSL} {
		probe := fmt.Sprintf("not applicable: GOOS=%s", runtime.GOOS)
		if cfg.Overrides[id] != "" {
			probe += "; the saved " + configKey(id) + " override is not used"
		}
		t.setUnresolved(id, probe)
		logRuntime(log, id, "", "", probe)
	}
	if err := resolveOne(&t, log, cfg, Bash, probeSh, argvSh); err != nil {
		t.setUnresolved(Bash, err.Error())
		logRuntime(log, Bash, "", "", err.Error())
	}
	return t, nil
}

// resolveOne applies config-override-then-probe to one runtime.
func resolveOne(t *Table, log *slog.Logger, cfg Config, id ID, probe func() (string, string, bool), argv func(string) []string) error {
	if override, ok := cfg.Overrides[id]; ok && override != "" {
		if !fileExists(override) {
			return &ConfigOverrideError{ID: string(id), ConfigKey: configKey(id), Path: override, Err: os.ErrNotExist}
		}
		if id == Pwsh {
			if _, cause, ok := choosePwshCandidate([]string{override}, launchPwshProbe); !ok {
				return &ConfigOverrideError{ID: string(id), ConfigKey: configKey(id), Path: override, Err: fmt.Errorf("%s", cause)}
			}
		}
		t.setResolved(id, Runtime{ID: id, Path: override, Source: SourceConfig, Argv: argv})
		logRuntime(log, id, override, SourceConfig, "")
		return nil
	}
	path, desc, ok := probe()
	if !ok {
		t.setUnresolved(id, desc)
		logRuntime(log, id, "", "", desc)
		return nil
	}
	t.setResolved(id, Runtime{ID: id, Path: path, Source: SourcePathProbe, Argv: argv})
	logRuntime(log, id, path, SourcePathProbe, "")
	return nil
}

// logRuntime emits one boot-receipt line. A non-empty probe means
// unresolved; otherwise path/source describe a resolved runtime.
func logRuntime(log *slog.Logger, id ID, path string, source Source, probe string) {
	if probe != "" {
		log.Info("exec runtime observed", "module", moduleName, "receipt", true, "runtime", string(id), "unresolved", true, "probe", probe)
		return
	}
	log.Info("exec runtime observed", "module", moduleName, "receipt", true, "runtime", string(id), "path", path, "source", string(source))
}

// Argv builders return argv (excluding argv[0], Runtime.Path) for a
// non-interactive run of command.
func argvPwsh(command string) []string {
	return []string{"-NoProfile", "-NonInteractive", "-Command", command}
}
func argvCmd(command string) []string { return []string{"/d", "/s", "/c", command} }

// cmd.exe does not consume CRT-escaped argv. With /s /c it removes exactly
// the wrapping quotes; the shell script inside them must reach it verbatim.
func windowsCmdCommandLine(executable, command string) string {
	return `"` + executable + `" /d /s /c "` + command + `"`
}
func argvBash(command string) []string { return []string{"-lc", command} }
func argvSh(command string) []string   { return []string{"-c", command} }

// argvWSL runs bash inside the default WSL distro; command must already use
// WSL-side paths (/mnt/c/Users/... not C:\Users\...) -- wsl.exe does not
// translate paths embedded in text handed to the inner bash -lc.
//
// "--exec", not "--": with "--" wsl.exe hands the command line to the distro's
// default shell, which expands $VAR and $(...) before bash -lc ever runs (bug
// gormlin_bugs:79: `X=1; echo "X=$X"` printed `X=`). "--exec" runs bash
// directly, so the script reaches it verbatim.
func argvWSL(command string) []string { return []string{"--exec", "bash", "-lc", command} }

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func lookPath(exe string) (path, probeDesc string, ok bool) {
	p, err := osexec.LookPath(exe)
	if err != nil {
		return "", "PATH probe for " + exe + ": " + err.Error(), false
	}
	return p, "", true
}

func probeWSL() (path, probeDesc string, ok bool) { return lookPath("wsl.exe") }
func probeSh() (path, probeDesc string, ok bool)  { return lookPath("sh") }

func probeCmd() (path, probeDesc string, ok bool) {
	if comspec := os.Getenv("COMSPEC"); comspec != "" && fileExists(comspec) {
		return comspec, "", true
	}
	p, desc, ok := lookPath("cmd.exe")
	if !ok {
		return "", "%COMSPEC% unset or missing; " + desc, false
	}
	return p, "", true
}
