//go:build windows

// Package portablepwsh keeps Gormlin's own copy of PowerShell 7 for
// Project-mode commands: the official portable zip, pinned by version, size
// and SHA-256. The Microsoft Store pwsh cannot serve them: it is a packaged
// app, so its children leave the job object, and it does not start inside the
// Project sandbox. Nothing here ever falls back to another PowerShell.
package portablepwsh

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
)

// release is one pinned archive.
type release struct {
	Version string
	Arch    string // the archive's own name for it: x64 or arm64
	Size    int64
	SHA256  string
	URL     string
}

// The current LTS release (aka.ms/pwsh-buildinfo-lts named v7.6.11 on
// 2026-12-21). The hashes come from that release's published hash file,
// https://github.com/PowerShell/PowerShell/releases/download/v7.6.11/hashes.sha256,
// the sizes from its asset list. To move to a new release, change all of these.
const (
	pinnedVersion = "7.6.11"
	releaseBase   = "https://github.com/PowerShell/PowerShell/releases/download/v" + pinnedVersion + "/"
	// installRevision orders two installs of one PowerShell version. Raise it
	// when the startup hook or what the install does to the files changes.
	installRevision = 1
)

var pinned = map[string]release{
	"amd64": {Version: pinnedVersion, Arch: "x64", Size: 109631526,
		SHA256: "6be9b24d7675e053209e4c7a388f01524d95c8eb083523b45ee40523d91a463a",
		URL:    releaseBase + "PowerShell-" + pinnedVersion + "-win-x64.zip"},
	"arm64": {Version: pinnedVersion, Arch: "arm64", Size: 102314695,
		SHA256: "ae726960c8259f5423cae95a2043c45550320077f4f24df5d75affc5f4d1e268",
		URL:    releaseBase + "PowerShell-" + pinnedVersion + "-win-arm64.zip"},
}

func pinnedRelease() release {
	if r, ok := pinned[runtime.GOARCH]; ok {
		return r
	}
	return release{Version: pinnedVersion, Arch: runtime.GOARCH} // no URL: Ensure refuses
}

// Runtime is a ready install. Dir must be readable and executable by the
// sandboxed child and never writable by it.
type Runtime struct {
	Version string
	Dir     string // the versioned folder holding everything below
	Pwsh    string // pwsh.exe
	Hook    string // the startup-hook assembly pwsh.exe loads by itself
	hkcuKey string
}

// HookEnv is the environment that switches the startup hook on: with it, this
// pwsh and every copy of it that it starts see an empty HKEY_CURRENT_USER and
// can start where the real HKCU\Environment is denied. Without it the hook
// does nothing.
//
// Do not set DOTNET_STARTUP_HOOKS to Hook instead. Every .NET program the
// command starts would inherit that, and one on an older .NET than this
// PowerShell's then crashes before its Main. The install names the hook in
// pwsh.runtimeconfig.json, which only this pwsh reads.
func (r Runtime) HookEnv() []string { return []string{hookKeyVariable + "=" + r.hkcuKey} }

func (r release) folder() string {
	return fmt.Sprintf("%s-%s-r%d", r.Version, r.Arch, installRevision)
}

func (m *Manager) dir() string { return filepath.Join(m.root, m.release.folder()) }

var folderPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)-(?:x64|arm64)-r(\d+)$`)

// olderFolder reports whether name is an install folder of an earlier version
// than current. A newer one belongs to a newer Gormlin and is left alone.
func olderFolder(name, current string) bool {
	a, b := folderPattern.FindStringSubmatch(name), folderPattern.FindStringSubmatch(current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i < len(a); i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}
