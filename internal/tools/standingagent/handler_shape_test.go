package standingagent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type configStub struct{ writes int }

func (s *configStub) ReadConfig(context.Context) (seam.ConfigView, error) {
	return seam.ConfigView{}, nil
}
func (s *configStub) ApplyConfig(context.Context, seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
	s.writes++
	return seam.ConfigApplyReceipt{}, nil
}

func TestHandlerExplainsDuplicateSaveIdentityFromToolWire(t *testing.T) {
	control := &configStub{}
	handler := Handler(Config{Lifetime: context.Background(), Store: &conversation.Store{}, Control: control})
	call := tools.ToolCall{ID: "retained-call", Name: ToolName, Arguments: json.RawMessage(`{"action":"save","standing_agent_id":"clock-smoke","expected_revision":5,"definition":{"standing_agent_id":"clock-smoke","expected_definition_revision":0,"election":{"database":"agents","memory_id":1,"expected_updated_at":"2026-10-16T19:23:23.7811495Z"}}}`)}
	result, err := handler(context.Background(), call)
	if err != nil || !result.IsError {
		t.Fatalf("handler result=%+v err=%v; want actionable shape refusal", result, err)
	}
	var reply errorReply
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		t.Fatalf("handler did not return structured error: %q (%v)", result.Content, err)
	}
	if reply.Code != seam.CodeConfigInvalid || !strings.Contains(reply.Message, "definition.standing_agent_id") || !strings.Contains(reply.Message, "remove the duplicate top-level") {
		t.Fatalf("duplicate identity error was not actionable: %+v", reply)
	}
	if control.writes != 0 {
		t.Fatalf("malformed wire call reached configuration authority %d times", control.writes)
	}
}

func TestToolDefinitionTeachesElectionSourceFormatAndValidatesActionSchema(t *testing.T) {
	definition := Definition()
	for _, phrase := range []string{"memory_type=agent_def", "Subject exactly", "flat TOON", "standing: true", "do not repeat it at the top level"} {
		if !strings.Contains(definition.Description, phrase) {
			t.Fatalf("tool description omits %q: %s", phrase, definition.Description)
		}
	}
	var schema map[string]any
	if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
		t.Fatalf("tool input schema is invalid JSON: %v", err)
	}
	if schema["type"] != "object" || schema["properties"] == nil {
		t.Fatalf("provider schema must use an object with properties at the root: %s", definition.InputSchema)
	}
	required, ok := schema["required"].([]any)
	if !ok || len(required) != 1 || required[0] != "action" {
		t.Fatalf("provider schema must require only the portable action discriminator: %#v", schema["required"])
	}
	for _, keyword := range []string{"oneOf", "not", "minimum", "maximum", "minLength", "maxLength"} {
		if schemaHasKeyword(t, schema, keyword) {
			t.Fatalf("provider-facing schema contains unsupported %q keyword", keyword)
		}
	}
	if schemaHasKeyword(t, schema, "anyOf") || schemaHasKeyword(t, schema, "const") {
		t.Fatalf("ordinary tool schema must not depend on composition or discriminator extensions: %s", definition.InputSchema)
	}
}

func schemaHasKeyword(t *testing.T, value any, keyword string) bool {
	t.Helper()
	switch node := value.(type) {
	case map[string]any:
		if _, ok := node[keyword]; ok {
			return true
		}
		for _, child := range node {
			if schemaHasKeyword(t, child, keyword) {
				return true
			}
		}
	case []any:
		for _, child := range node {
			if schemaHasKeyword(t, child, keyword) {
				return true
			}
		}
	}
	return false
}
