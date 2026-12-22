package mcpclient

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/sandbox/runnerfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const hostServerWays = "in Admin > Integrations, set this server's Launch mode to Container, move the server out of this folder, or remove it."

// HostPrograms are the files and folders a stdio server in Host launch mode
// runs from: its executable, its working directory, and what a known runner is
// told to run. Disabled servers count, because an agent can enable one. A path
// the server only receives as data is not here.
func HostPrograms(cfg seam.MCPServerConfig) []credentialpaths.HostProgram {
	if cfg.Transport != seam.MCPTransportStdio || cfg.Sandbox != nil && cfg.Sandbox.Mode == seam.SandboxContainer {
		return nil
	}
	name := "the MCP server \"" + cfg.Name + "\""
	var out []credentialpaths.HostProgram
	add := func(path, shown string) {
		if path, err := filepath.Abs(path); err == nil {
			out = append(out, credentialpaths.HostProgram{Name: name, Path: path, Shown: shown, Ways: hostServerWays})
		}
	}
	command := cfg.Command
	if found, err := exec.LookPath(command); err == nil {
		command = found
	}
	if strings.ContainsAny(command, `/\`) {
		add(command, "")
	}
	dir := cfg.WorkingDirectory
	if dir == "" {
		dir, _ = os.Getwd() // where such a server starts
	}
	add(dir, "")
	for _, path := range runnerfiles.Files(dir, command, cfg.Arguments) {
		add(path, "")
	}
	// Folders these variables name are searched for code. Values stay unshown.
	for variable, value := range cfg.Environment {
		switch strings.ToUpper(variable) {
		case "PATH", "PYTHONPATH", "NODE_PATH":
			for _, path := range filepath.SplitList(value) {
				if path != "" {
					add(runnerfiles.Against(dir, path), "a folder in its "+variable+" setting")
				}
			}
		}
	}
	return out
}
