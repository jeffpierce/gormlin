//go:build !linux

package appserver

// LaunchedFiles is only needed on Linux, where Codex starts itself again inside
// its own sandbox. On macOS and Windows it stays outside.
func (c *Conn) LaunchedFiles() ([]string, error) { return nil, nil }
