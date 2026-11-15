package mcpclient

import (
	"strings"
	"testing"
)

func TestResolvedEnvironmentListsConfiguredOverridesAndCandidateWithheldNames(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test-parent-anthropic")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "test-parent-claude")
	t.Setenv("OPENAI_API_KEY", "test-parent-openai")

	env, withheld, targets, sources := resolvedEnvironment(
		map[string]string{"OPENAI_API_KEY": "configured-mcp-key"},
		map[string]string{"MCP_SERVER_KEY": "ANTHROPIC_API_KEY"},
	)
	values := make(map[string]string, len(env))
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok {
			values[name] = value
		}
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if _, ok := values[name]; ok {
			t.Fatalf("inherited credential %s entered the configured overrides", name)
		}
	}
	if values["OPENAI_API_KEY"] != "configured-mcp-key" {
		t.Fatalf("explicit config value was not retained: %q", values["OPENAI_API_KEY"])
	}
	if values["MCP_SERVER_KEY"] != "test-parent-anthropic" {
		t.Fatalf("explicit source mapping was not retained: %q", values["MCP_SERVER_KEY"])
	}
	if !containsName(withheld, "ANTHROPIC_API_KEY") || !containsName(withheld, "CLAUDE_CODE_OAUTH_TOKEN") || containsName(withheld, "OPENAI_API_KEY") {
		t.Fatalf("candidate withheld names do not match configured overrides: %v", withheld)
	}
	if !containsName(targets, "OPENAI_API_KEY") || !containsName(targets, "MCP_SERVER_KEY") || !containsName(sources, "ANTHROPIC_API_KEY") {
		t.Fatalf("explicit environment names were not observed: targets=%v sources=%v", targets, sources)
	}
}

func containsName(names []string, target string) bool {
	for _, name := range names {
		if name == target {
			return true
		}
	}
	return false
}
