package mcpclient

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Which servers make a project read-only in Project mode. The project and the
// folder the servers otherwise start in lie side by side.
func TestServersThatRunFromAProject(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, work := filepath.Join(base, "project"), filepath.Join(base, "work")
	for _, dir := range []string{filepath.Join(project, "sub"), work} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(project, "server.py")
	stdio := func(edit func(*seam.MCPServerConfig)) seam.MCPServerConfig {
		cfg := seam.MCPServerConfig{Name: "fixture", Enabled: true, Transport: seam.MCPTransportStdio, Command: "fixture-server", WorkingDirectory: work}
		edit(&cfg)
		return cfg
	}
	for name, test := range map[string]struct {
		cfg   seam.MCPServerConfig
		holds bool
	}{
		"its executable":     {stdio(func(c *seam.MCPServerConfig) { c.Command = filepath.Join(project, "server") }), true},
		"a disabled server":  {stdio(func(c *seam.MCPServerConfig) { c.Command, c.Enabled = filepath.Join(project, "server"), false }), true},
		"its working folder": {stdio(func(c *seam.MCPServerConfig) { c.WorkingDirectory = filepath.Join(project, "sub") }), true},
		"its script":         {stdio(func(c *seam.MCPServerConfig) { c.Command, c.Arguments = "python3", []string{script} }), true},
		"its project option": {stdio(func(c *seam.MCPServerConfig) {
			c.Command, c.Arguments = "uv", []string{"run", "--project", project, "server"}
		}), true},
		"a code search path": {stdio(func(c *seam.MCPServerConfig) {
			c.Command, c.Environment = "python3", map[string]string{"PYTHONPATH": project}
		}), true},
		"the project as data": {stdio(func(c *seam.MCPServerConfig) {
			c.Command, c.Arguments = "npx", []string{"-y", "@modelcontextprotocol/server-filesystem", project}
		}), false},
		"a file in it as data": {stdio(func(c *seam.MCPServerConfig) {
			c.Command, c.Arguments = "uvx", []string{"mcp-server-sqlite", "--db-path", filepath.Join(project, "app.db")}
		}), false},
		"data of a program not known": {stdio(func(c *seam.MCPServerConfig) { c.Arguments = []string{"--root", project} }), false},
		"a container": {stdio(func(c *seam.MCPServerConfig) {
			c.WorkingDirectory, c.Sandbox = project, &seam.MCPSandbox{Mode: seam.SandboxContainer, Image: "fixture"}
		}), false},
		"a server elsewhere": {seam.MCPServerConfig{Name: "fixture", Transport: "streamable-http", URL: "http://127.0.0.1:1"}, false},
	} {
		why := credentialpaths.ProjectReadOnly(project, credentialpaths.Sources{HostPrograms: func() []credentialpaths.HostProgram { return HostPrograms(test.cfg) }})
		if (why != nil) != test.holds {
			t.Errorf("%s: %+v, want read-only=%v", name, why, test.holds)
		}
		if why != nil && (!strings.Contains(why.Message, `MCP server "fixture"`) || !strings.Contains(why.Message, "Launch mode to Container")) {
			t.Errorf("%s: %s", name, why.Message)
		}
		if name == "a code search path" && !strings.Contains(why.Message, "its PYTHONPATH setting") {
			t.Errorf("an environment value is shown: %s", why.Message)
		}
	}
}
