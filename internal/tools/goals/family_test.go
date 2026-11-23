package goals

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestBuildCommandUsesHostDeliveredInputWhenContextWasBuiltEarly(t *testing.T) {
	exec := toolContext()
	exec.LatestHumanInput = func() seam.OpaqueID { return "operator-inbox-item" }
	_, caller, err := buildCommand(exec, "call-1", "principal-1", params{Action: "create", Objective: "Synthetic operator request"})
	if err != nil {
		t.Fatal(err)
	}
	if !caller.DirectHumanRequest || caller.SourceHumanMessageID != "operator-inbox-item" {
		t.Fatalf("caller did not carry host-delivered input provenance: %+v", caller)
	}
}

func TestBuildCommandDoesNotInferHumanIntentWithoutHostInput(t *testing.T) {
	exec := toolContext()
	_, caller, err := buildCommand(exec, "call-1", "principal-1", params{Action: "create", Objective: "Synthetic request"})
	if err != nil {
		t.Fatal(err)
	}
	if caller.DirectHumanRequest || caller.SourceHumanMessageID != "" {
		t.Fatalf("caller invented direct human provenance: %+v", caller)
	}
}

func TestBuildCommandPrefersLatestHostInputOverCapturedInput(t *testing.T) {
	exec := toolContext()
	exec.HumanSourceMessageID = "initial-human-message"
	exec.LatestHumanInput = func() seam.OpaqueID { return "later-human-steering" }
	_, caller, err := buildCommand(exec, "call-1", "principal-1", params{Action: "create", Objective: "Synthetic operator request"})
	if err != nil {
		t.Fatal(err)
	}
	if caller.SourceHumanMessageID != "later-human-steering" {
		t.Fatalf("caller used %q, want latest host-stamped input", caller.SourceHumanMessageID)
	}
}

func TestDefinitionExplainsMutationIdentityAndOptionalRevision(t *testing.T) {
	definition := Definition()
	for _, phrase := range []string{
		"takes the exact goal_id",
		"goal context or a returned goal view",
		"read only if you don't have it",
		"goal_revision is optional and only recorded",
		"Create omits goal_id.",
		"pause or stop your own goal",
		"resume a pause you made yourself",
		"a pause the operator made",
	} {
		if !strings.Contains(definition.Description, phrase) {
			t.Fatalf("tool description omits %q: %s", phrase, definition.Description)
		}
	}

	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
		t.Fatalf("tool input schema is invalid JSON: %v", err)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "action" {
		t.Fatalf("portable conditional action shape changed: required=%v", schema.Required)
	}
	for field, phrase := range map[string]string{
		"goal_id":       "Required for every action except create",
		"goal_revision": "never required, compared or refused",
	} {
		var property struct {
			Description string `json:"description"`
		}
		if err := json.Unmarshal(schema.Properties[field], &property); err != nil || !strings.Contains(property.Description, phrase) {
			t.Fatalf("schema property %q omits %q: %s (err=%v)", field, phrase, property.Description, err)
		}
	}
}

func toolContext() tools.ExecutionContext {
	return tools.ExecutionContext{
		OperationID: "operation-1", StandingAgentID: "agent-1",
		AcceptedOrigin:     &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal-1"}}},
		ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation-1", StandingAgentID: "agent-1"},
	}
}
