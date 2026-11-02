package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateMCPSandbox checks one server's sandbox field at the Admin patch
// boundary. A stored value is not checked at load; the launch refuses it.
func validateMCPSandbox(server seam.MCPServerConfig) error {
	box := server.Sandbox
	if box == nil {
		return nil
	}
	if server.Transport != "stdio" {
		return fmt.Errorf("MCP server %q: only a stdio server runs a process to sandbox", server.Name)
	}
	switch box.Mode {
	case seam.SandboxOS:
		if box.Image != "" {
			return fmt.Errorf("MCP server %q: an os sandbox takes no image", server.Name)
		}
	case seam.SandboxContainer:
		if !validToken(box.Image) {
			return fmt.Errorf("MCP server %q: a container sandbox needs the image you chose", server.Name)
		}
	default:
		return fmt.Errorf("MCP server %q: sandbox mode must be os or container", server.Name)
	}
	return nil
}

func cloneMCPSandbox(box *seam.MCPSandbox) *seam.MCPSandbox {
	if box == nil {
		return nil
	}
	out := *box
	return &out
}
