package anthropic

import (
	"encoding/json"
	"strings"
	"testing"
)

type diagnosticTool struct {
	Name string `json:"name"`
}

func TestProviderErrorDiagnosticExcludesFreeFormBody(t *testing.T) {
	e := &providerError{bodyPrefix: []byte(`{"error":{"type":"invalid_request_error","message":"thinking.display rejected beside user-secret-example"}}`)}
	kind, fields := e.diagnosticShape()
	if kind != "invalid_request_error" || fields != "thinking" || strings.Contains(fields, "user-secret") {
		t.Fatalf("unsafe or missing diagnostic: %q %q", kind, fields)
	}
}

func TestProviderErrorDiagnosticExtractsOnlyToolPath(t *testing.T) {
	e := &providerError{bodyPrefix: []byte(`{"error":{"type":"invalid_request_error","message":"tools.12.input_schema: rejected user-secret-example"}}`)}
	if path := e.diagnosticToolPath(); path != "tools.12.input_schema" {
		t.Fatalf("tool path = %q", path)
	}
}

func TestProviderErrorDiagnosticJoinsToolIndexWithoutRetainingProviderText(t *testing.T) {
	names := []string{"ask_user", "browser", "subagent", "clock", "computer_use", "context_compact", "dag_hold", "exec", "fs", "harness_screenshot", "jobs", "palace", "provider_models", "recent_actions", "review", "standing_agent", "web_search", "worker_control", "worker_recovery"}
	request, err := json.Marshal(struct {
		Tools []diagnosticTool `json:"tools"`
	}{Tools: toolNameEntries(names)})
	if err != nil {
		t.Fatal(err)
	}
	e := &providerError{bodyPrefix: []byte(`{"error":{"type":"invalid_request_error","message":"tools.15.custom.input_schema: unsupported oneOf; user-secret-example"}}`)}
	path, name, cause := e.diagnosticToolFailure(request)
	if path != "tools.15.custom.input_schema" || name != "standing_agent" || cause != "unsupported_schema_feature" {
		t.Fatalf("diagnostic = (%q, %q, %q)", path, name, cause)
	}
	if strings.Contains(path+name+cause, "user-secret") {
		t.Fatal("provider free-form detail leaked into diagnostic")
	}
}

func toolNameEntries(names []string) []diagnosticTool {
	out := make([]diagnosticTool, len(names))
	for i, name := range names {
		out[i].Name = name
	}
	return out
}
