//go:build windows

package jobprocess

import (
	"sync"

	"golang.org/x/sys/windows"
)

// hostPackaged reports whether this process runs with a package identity it
// was only handed by its launcher: Gormlin started from a Microsoft Store pwsh
// (Start-Process) carries the PowerShell package identity without being in
// that package's Desktop AppX container. Gormlin's own image is never in a
// package it could own, so any identity here is inherited.
var hostPackaged = sync.OnceValue(func() bool { return packaged(windows.CurrentProcess()) })

// rootDesktopPolicy picks the desktop-app policy a job root is created with.
//
// An App Execution Alias root (Store pwsh) and every root of an unpackaged
// host keep BREAKAWAY_DISABLE_PROCESS_TREE: a packaged descendant's children
// then stay in its package environment and so in our job.
//
// A non-alias root of a packaged host is created with ENABLE_PROCESS_TREE,
// which creates it without the host's package identity. With DISABLE it
// inherited that identity and was pinned to a package environment it is not
// in; the WSL client then re-launches itself to drop the identity, and that
// fails with ERROR_PROCESS_NOT_IN_JOB (759) whenever no process of the package
// runs in a Desktop AppX container in the session (observed 2026-12-01 with
// the real launcher: wsl.exe -e echo exited 0xFFFFFFFF, 3 of 3).
func rootDesktopPolicy(alias bool) uint32 {
	if !alias && hostPackaged() {
		return desktopAppBreakawayEnableProcessTree
	}
	return desktopAppBreakawayDisableProcessTree
}

// desktopPolicyFields names the policy a root was created with and, when the
// host's identity was withheld, why.
func desktopPolicyFields(policy uint32) []any {
	switch policy {
	case desktopAppBreakawayEnableProcessTree:
		return []any{"desktop_policy", "enable_process_tree", "host_packaged", true,
			"desktop_policy_reason", "the host carries a package identity it was launched with; a non-packaged root is created without it, so it is not pinned to a package environment it is not in"}
	case desktopAppBreakawayDisableProcessTree:
		return []any{"desktop_policy", "disable_process_tree", "host_packaged", hostPackaged()}
	}
	return nil
}
