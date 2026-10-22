package config

// ToolsConfig is the tools.* configuration section: operator overrides for
// exec runtimes and the workspace root. Empty runtime overrides mean discover
// on the host; unavailable explicit paths remain visible and unresolved for
// that runtime only.
type ToolsConfig struct {
	// ExecRuntimes maps a runtime id (pwsh, cmd, bash, wsl) to an explicit
	// interpreter path. An unavailable path stays saved and unresolved for that
	// runtime; it does not invalidate other settings or runtimes.
	ExecRuntimes map[string]string
	// WorkspaceRoot, when set, overrides workspace discovery entirely.
	WorkspaceRoot string
}

var execRuntimeIDs = map[string]bool{"pwsh": true, "cmd": true, "bash": true, "wsl": true}
