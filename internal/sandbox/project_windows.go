//go:build windows

package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/psec"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// projectCapabilities let a Project child reach the network; Windows blocks
// it otherwise. They grant no files and no registry keys.
const projectCapabilities = "internetClient,privateNetworkClientServer"

// wrapProject puts the launch in its own process security environment: an app
// container whose file access is the listed folders, enforced by a driver. No
// file permission changes.
func (c *Confiner) wrapProject(l launchSpec, exe string, args []string) (wrapped, error) {
	if err := psec.Supported(); err != nil {
		return wrapped{}, fmt.Errorf("%w: Project-mode commands need a current Windows 11 (24H2 or later with the August 2026 update); Full mode still works: %v", ErrNoMechanism, err)
	}
	spec, err := projectSpec(l)
	if err != nil {
		return wrapped{}, err
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	if err := c.CloseUserKeys(); err != nil {
		return wrapped{}, err
	}
	env, err := c.createEnvironment(spec, log)
	if err != nil {
		return wrapped{}, fmt.Errorf("create the process security environment: %w", err)
	}
	return wrapped{exe: exe, args: args, mechanism: "windows_process_security_environment", confinement: seam.ConfineProject,
		environment: uintptr(env), release: sync.OnceFunc(func() { psec.Close(env) })}, nil
}

// CloseUserKeys makes sure no Project command, Gormlin's own or one of a Codex
// turn, can read the user's environment variables in the registry. It fails
// when that cannot be shown, and the command or turn must then be refused.
func (c *Confiner) CloseUserKeys() error {
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	if len(c.GuardedKeys) == 0 {
		return errors.New("no user environment keys are configured to protect")
	}
	if err := psec.Supported(); err != nil {
		return err
	}
	// A sign-in without the marker group must not lead to a changed key.
	token, err := ProjectToken()
	if err != nil {
		return err
	}
	defer token.Close()
	if err := guardKeys(c.GuardedKeys, c.DataRoot, log); err != nil {
		return err
	}
	return c.proveKeysClosed(token, log)
}

// projectSpec is the environment's path list. In Windows a grant below a
// denied folder wins, so nothing inside a protected location is granted.
func projectSpec(l launchSpec) (psec.Spec, error) {
	spec := psec.Spec{Capabilities: projectCapabilities, ReadWrite: l.writeRoots()}
	home, err := os.UserHomeDir()
	if err != nil {
		return psec.Spec{}, err
	}
	for _, d := range l.project.denied {
		spec.Deny = append(spec.Deny, deniable(d.Path))
	}
	for _, root := range append([]string{l.workspace}, l.project.added...) {
		if filepath.Dir(root) == root {
			return psec.Spec{}, fmt.Errorf("%q is a whole drive, so a Project-mode command could read everything on it; use a folder inside it", root)
		}
		if within(root, home) && !within(home, root) {
			return psec.Spec{}, fmt.Errorf("%q contains your user profile, so a Project-mode command could read everything in it; use a folder that does not", root)
		}
	}
	for _, mount := range l.project.readOnly {
		added := slices.Contains(l.project.added, mount.real)
		if !added && (belowAny(spec.ReadWrite, mount.real) || within(mount.real, home)) {
			continue // a tool folder inside the project stays writable
		}
		if belowAny(spec.Deny, mount.real) {
			if added {
				return psec.Spec{}, fmt.Errorf("added folder %q is inside a protected location", mount.real)
			}
			continue
		}
		spec.ReadOnly = append(spec.ReadOnly, mount.real)
	}
	return spec, nil
}

// deniable is path, or the first folder on the way to it that does not exist:
// Windows refuses a denied path whose parent is missing. The path cannot be
// made while the folder it would lie in is denied.
func deniable(path string) string {
	for {
		parent := filepath.Dir(path)
		if _, err := os.Lstat(parent); parent == path || !errors.Is(err, os.ErrNotExist) {
			return path
		}
		path = parent
	}
}

// projectRuntimeMounts are the installed programs on the operator's PATH. A
// program is granted as its whole folder under the place it is installed in,
// because its files sit beside its bin folder. Other PATH folders count only
// outside the user's profile: there they are the user's own files.
func projectRuntimeMounts() []projectMount {
	home, _ := os.UserHomeDir()
	local := os.Getenv("LOCALAPPDATA")
	places := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramW6432"), os.Getenv("ProgramData")}
	if local != "" {
		places = append(places, filepath.Join(local, "Programs"), filepath.Join(local, "Microsoft", "WinGet", "Packages"))
	}
	var folders []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) || filepath.Dir(filepath.Clean(dir)) == filepath.Clean(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if within(os.Getenv("SystemRoot"), dir) {
			continue // Windows lets every app container read its programs
		}
		installed := false
		for _, place := range places {
			if place == "" || !within(place, dir) || strings.EqualFold(filepath.Clean(place), dir) {
				continue
			}
			rel, _ := filepath.Rel(place, dir)
			first, _, _ := strings.Cut(rel, string(filepath.Separator))
			dir, installed = filepath.Join(place, first), true
			break
		}
		if !installed && (home == "" || within(home, dir)) {
			continue
		}
		if !slices.ContainsFunc(folders, func(f string) bool { return strings.EqualFold(f, dir) }) {
			folders = append(folders, dir)
		}
	}
	return runtimeMounts(folders)
}

// sameSpelling reports that real, a path with its links resolved, is path
// itself; Windows ignores case and may be given the short 8.3 form.
func sameSpelling(real, path string) bool {
	path = filepath.Clean(path)
	short, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	long := make([]uint16, windows.MAX_LONG_PATH)
	if n, err := windows.GetLongPathName(short, &long[0], uint32(len(long))); err == nil && n > 0 && int(n) < len(long) {
		path = windows.UTF16ToString(long[:n])
	}
	return strings.EqualFold(real, path)
}

// proven remembers, for this run of Gormlin, which keys a sandboxed command
// was seen to be refused.
var proven struct {
	sync.Mutex
	keys map[string]bool
}

// proveKeysClosed runs Windows' own reg.exe in a throwaway environment, once
// per Gormlin start, and fails unless it is refused every guarded key. The
// environment holds the registryRead capability, which Project commands do not
// get, so both kinds of permission that let app containers in are tested.
func (c *Confiner) proveKeysClosed(token windows.Token, log *slog.Logger) error {
	id := strings.Join(c.GuardedKeys, "|")
	proven.Lock()
	defer proven.Unlock()
	if proven.keys[id] {
		return nil
	}
	started := time.Now()
	env, err := c.createEnvironment(psec.Spec{Capabilities: "registryRead"}, log)
	if err != nil {
		return fmt.Errorf("create the environment for the registry check: %w", err)
	}
	defer psec.Close(env)
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	// /ve only opens the key; a listing also fails on one unreadable subkey.
	readable := func(key string) (bool, error) {
		code, err := psec.Run(env, token, reg, windows.ComposeCommandLine([]string{reg, "query", `HKCU\` + key, "/ve"}),
			[]string{"SystemRoot=" + os.Getenv("SystemRoot"), "LOCALAPPDATA=" + os.Getenv("LOCALAPPDATA")}, 30*time.Second)
		if err == nil && code > 1 {
			err = fmt.Errorf("reg.exe ended with code 0x%X", code)
		}
		if err != nil {
			err = fmt.Errorf("check that Project commands cannot read your environment variables in the registry: %w", err)
		}
		return code == 0, err
	}
	// Every app container can read Control Panel. If this one cannot, its
	// refusal of the other keys proves nothing.
	if ok, err := readable("Control Panel"); err != nil || !ok {
		return cmp.Or(err, errors.New("the check that Project commands cannot read your environment variables in the registry could not run"))
	}
	for _, key := range c.GuardedKeys {
		if ok, err := readable(key); err != nil {
			return err
		} else if ok {
			return fmt.Errorf("a sandboxed command could still read HKCU\\%s, where API keys may be stored", key)
		}
	}
	log.Info("Project commands cannot read the user environment keys", "module", "sandbox", "receipt", true,
		"keys", c.GuardedKeys, "check", "reg query refused inside the sandbox", "elapsed_ms", time.Since(started).Milliseconds())
	if proven.keys == nil {
		proven.keys = map[string]bool{}
	}
	proven.keys[id] = true
	return nil
}
