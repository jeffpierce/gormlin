// Package container runs an agent's child processes (exec commands and MCP
// stdio servers) in a docker or podman container when the operator opted that
// agent into seam.SandboxContainer. It builds the `<runtime> run` command line
// and owns detection and killing; the callers keep owning process lifetime.
// A missing runtime or image refuses the command with its cause. There is no
// fallback to host execution.
package container
