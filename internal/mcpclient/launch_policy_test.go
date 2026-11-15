package mcpclient

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Inspect the actual prepared host command. Never connect/start the transport,
// so no MCP executable, provider, credential store or network is contacted.
func TestStdioHostPreparedPolicyMatchesEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "synthetic-inherited-marker")
	t.Setenv("GORMLIN_POLICY_MARKER", "synthetic-host-marker")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	cfg := seam.MCPServerConfig{Name: "synthetic-policy", Command: exe,
		Sandbox:     &seam.MCPSandbox{Mode: seam.SandboxOS},
		Environment: map[string]string{"GORMLIN_POLICY_MARKER": "synthetic-override-marker"}}
	confiner := &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, Log: log}
	_, _, command, release, err := stdioTransport(context.Background(), cfg, nil, "synthetic-operation", 1, 1, log, confiner)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if command.Process != nil {
		t.Fatal("preparing transport started a process")
	}
	values := policyEnvironment(command.Env)
	if values["ANTHROPIC_API_KEY"] != "synthetic-inherited-marker" || values["GORMLIN_POLICY_MARKER"] != "synthetic-override-marker" {
		t.Fatal("prepared host environment lost inheritance or configured override")
	}
	got := logs.String()
	if !strings.Contains(got, `"decision":"host_unrestricted"`) || !strings.Contains(got, `"mechanism":"none"`) || strings.Contains(got, "withheld") {
		t.Fatal("host diagnostic does not describe unrestricted inheritance")
	}
	for _, marker := range []string{"synthetic-inherited-marker", "synthetic-host-marker", "synthetic-override-marker"} {
		if strings.Contains(got, marker) {
			t.Fatal("environment value appeared in diagnostic")
		}
	}
	t.Log("Prepared production host command only: inherited marker, configured override, no started process, truthful redacted diagnostic.")
}

func TestStdioContainerPolicyNamesRuntimeCLIAndConfiguredPassThrough(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "synthetic-filtered-marker")
	configured, withheld, targets, sources := resolvedEnvironment(nil, map[string]string{"MCP_SERVER_KEY": "ANTHROPIC_API_KEY"})
	values := policyEnvironment(runtimeCLIEnv(configured))
	if _, ok := values["ANTHROPIC_API_KEY"]; ok || values["MCP_SERVER_KEY"] != "synthetic-filtered-marker" {
		t.Fatal("runtime CLI environment does not filter inherited provider key and preserve explicit source")
	}
	var logs bytes.Buffer
	logStdioLaunchPolicy(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)), "synthetic-container", "synthetic-operation", 1, 1, true, withheld, targets, sources)
	got := logs.String()
	for _, want := range []string{`"decision":"container_configured_environment"`, "runtime_cli_withheld_provider_names", "image environment"} {
		if !strings.Contains(got, want) {
			t.Fatal("container diagnostic missing environment boundary")
		}
	}
	if strings.Contains(got, "synthetic-filtered-marker") || strings.Contains(got, "host_unrestricted") {
		t.Fatal("container diagnostic leaked a value or reported host mode")
	}
	t.Log("Inspected container environment helper and diagnostic only; no runtime probe, image, or container launched.")
}

func policyEnvironment(env []string) map[string]string {
	values := map[string]string{}
	for _, entry := range env {
		if name, value, ok := strings.Cut(entry, "="); ok {
			values[name] = value
		}
	}
	return values
}
