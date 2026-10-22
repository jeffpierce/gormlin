package exec

import (
	"context"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

// probePwsh checks every PATH candidate and registered PowerShellCore install.
// It launch-probes each one because a PATH hit can be a zero-byte App Execution
// Alias that cannot start from our launcher.
func probePwsh() (path, probeDesc string, ok bool) {
	locations, registryError := registeredPowerShellLocations()
	path, probeDesc, ok = choosePwshCandidate(pwshCandidatePaths(os.Getenv("PATH"), locations), launchPwshProbe)
	if ok || registryError == "" {
		return path, probeDesc, ok
	}
	return "", probeDesc + "; PowerShell installation registry lookup: " + registryError, false
}

// pwshCandidatePaths uses PATH and PowerShell's own InstalledVersions registry
// records. The registry stores the active installation directory; encoding a
// versioned Program Files layout here misses custom and per-user installs.
func pwshCandidatePaths(pathEnv string, installLocations []string) []string {
	var candidates []string
	seen := make(map[string]bool)
	add := func(path string) {
		if path == "" {
			return
		}
		path = filepath.Clean(path)
		key := strings.ToLower(path)
		if !seen[key] {
			seen[key] = true
			candidates = append(candidates, path)
		}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir = strings.Trim(strings.TrimSpace(dir), `"`); dir != "" {
			add(filepath.Join(dir, "pwsh.exe"))
		}
	}
	for _, location := range installLocations {
		if strings.TrimSpace(location) != "" {
			add(filepath.Join(location, "pwsh.exe"))
		}
	}
	return candidates
}

// registeredPowerShellLocations reads the installation locations maintained
// by PowerShell 7 itself. Both registry views are checked because either
// machine-wide or per-user setup may use a view different from this process.
func registeredPowerShellLocations() ([]string, string) {
	const root = `SOFTWARE\Microsoft\PowerShellCore\InstalledVersions`
	var locations []string
	var failures []string
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, root, registry.READ|view)
		if err != nil {
			if err != registry.ErrNotExist {
				failures = append(failures, err.Error())
			}
			continue
		}
		names, readErr := key.ReadSubKeyNames(-1)
		key.Close()
		if readErr != nil {
			failures = append(failures, readErr.Error())
			continue
		}
		for _, name := range names {
			child, openErr := registry.OpenKey(registry.LOCAL_MACHINE, root+`\`+name, registry.QUERY_VALUE|view)
			if openErr != nil {
				failures = append(failures, openErr.Error())
				continue
			}
			location, _, valueErr := child.GetStringValue("InstallLocation")
			child.Close()
			if valueErr != nil {
				failures = append(failures, valueErr.Error())
				continue
			}
			locations = append(locations, location)
		}
	}
	sort.Strings(locations)
	return locations, strings.Join(failures, "; ")
}

func choosePwshCandidate(candidates []string, launch func(string) error) (path, probeDesc string, ok bool) {
	var rejected []string
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			rejected = append(rejected, candidate+": stat: "+err.Error())
			continue
		}
		if info.IsDir() {
			rejected = append(rejected, candidate+": directory, not an executable")
			continue
		}
		if info.Size() == 0 {
			rejected = append(rejected, candidate+": zero-byte executable (possible app execution alias)")
			continue
		}
		if err := launch(candidate); err != nil {
			rejected = append(rejected, candidate+": launch probe: "+err.Error())
			continue
		}
		return candidate, "", true
	}
	if len(rejected) == 0 {
		return "", "no pwsh.exe found on PATH or in conventional PowerShell 7 locations", false
	}
	return "", fmt.Sprintf("no launchable pwsh.exe; checked candidates: %s", strings.Join(rejected, "; ")), false
}

// A no-profile, no-output process start is the only reliable way to establish
// that this path can run; existence alone accepts aliases and broken installs.
// Use the same base environment as exec children, without logging its values.
func launchPwshProbe(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := osexec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-Command", "exit 0")
	cmd.Env = buildEnv(nil, os.Environ(), "windows")
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("probe timed out: %w", ctx.Err())
		}
		return err
	}
	return nil
}
