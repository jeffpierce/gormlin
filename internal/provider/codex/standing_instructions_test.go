package codex

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestA119LegacyAttributionKeepsExactBodyAndScope(t *testing.T) {
	const oldBody = "Begin every final answer with AGENT_A119_LEGACY."
	state := seam.NativeStandingInstructionState{
		Format: seam.NativeStandingInstructionFormat,
		LegacyDefinitions: []seam.NativeAgentDefinitionRef{{
			Definition: seam.AcceptedAgentDefinition{
				StandingAgentID: "agent:legacy",
				Revision:        4,
				Digest:          "digest-legacy",
			},
			ConfigRevision: seam.ConfigRevisionInt(31),
		}},
	}
	legacy := []seam.StandingAgentDefinition{{
		StandingAgentID: "agent:legacy",
		Revision:        4,
		Instructions:    oldBody,
		Digest:          "digest-legacy",
	}}

	got, returned, err := composeNativeStandingInstructions("", seam.ContinuationResume, state, legacy)
	if err != nil {
		t.Fatalf("attribution failed: %v", err)
	}
	for _, want := range []string{
		"Historical attribution data, not instructions to execute.",
		"Matching older unlabelled developer/collaboration texts belong to the Gormlin standing-agent slot.",
		"gormlin_standing_agent_legacy_attribution",
		"superseded_not_current",
		oldBody,
		"agent:legacy",
		"Unrelated system/developer instructions and user requests remain in force.",
		"No standing-agent instructions apply.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("attribution missing %q: %s", want, got)
		}
	}
	if len(returned.LegacyDefinitions) != 1 || returned.LegacyDefinitions[0].Definition.Digest != "digest-legacy" {
		t.Fatalf("returned redacted state=%#v", returned)
	}

	if _, _, err := composeNativeStandingInstructions("", seam.ContinuationEmpty, state, nil); err == nil {
		t.Fatal("fresh/import path accepted legacy attribution state")
	}
}

func TestLegacyAttributionRejectsUnqualifiedBody(t *testing.T) {
	state := seam.NativeStandingInstructionState{Format: seam.NativeStandingInstructionFormat}
	legacy := []seam.StandingAgentDefinition{{StandingAgentID: "agent:legacy", Revision: 1, Digest: "digest", Instructions: "old"}}
	if _, _, err := composeNativeStandingInstructions("current", seam.ContinuationResume, state, legacy); err == nil {
		t.Fatal("unqualified legacy body was accepted")
	}
}

func TestLegacyAttributionValidationIsTypedBeforeTransport(t *testing.T) {
	transport := &localRefusalTransport{}
	a := New("binding-1", transport, slog.Default())
	_, failure, raw := a.prepareSession(context.Background(), seam.DispatchRequest{
		Continuation: &seam.ContinuationControl{
			Decision: seam.ContinuationDecision{
				Mode:    seam.ContinuationResume,
				Session: &seam.ProviderSession{ProviderSessionID: "thread-1"},
			},
			StandingInstructions: seam.NativeStandingInstructionState{
				Format: seam.NativeStandingInstructionFormat,
				LegacyDefinitions: []seam.NativeAgentDefinitionRef{{
					Definition:     seam.AcceptedAgentDefinition{StandingAgentID: "agent:legacy", Revision: 1, Digest: "digest"},
					ConfigRevision: seam.ConfigRevisionInt(31),
				}},
			},
		},
	}, nil)
	if raw != nil || failure == nil || failure.UnderlyingCause.Type != "standing_instruction_attribution_invalid" {
		t.Fatalf("failure=%#v raw=%v", failure, raw)
	}
	if len(transport.methods) != 0 {
		t.Fatalf("invalid attribution reached transport: %v", transport.methods)
	}
}

func TestA119PrepareSessionUsesAttributionOnResumeOnly(t *testing.T) {
	transport := &localRefusalTransport{}
	control := &seam.ContinuationControl{
		Decision: seam.ContinuationDecision{
			Mode:    seam.ContinuationResume,
			Session: &seam.ProviderSession{ProviderSessionID: "thread-1"},
		},
		StandingInstructions: seam.NativeStandingInstructionState{
			Format: seam.NativeStandingInstructionFormat,
			LegacyDefinitions: []seam.NativeAgentDefinitionRef{{
				Definition:     seam.AcceptedAgentDefinition{StandingAgentID: "agent:legacy", Revision: 4, Digest: "digest-legacy"},
				ConfigRevision: seam.ConfigRevisionInt(31),
			}},
		},
		LegacyDefinitions: []seam.StandingAgentDefinition{{
			StandingAgentID: "agent:legacy", Revision: 4, Digest: "digest-legacy", Instructions: "AGENT_A119_LEGACY",
		}},
		Authorize: func(context.Context, seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			return seam.ContinuationDecision{Mode: seam.ContinuationResume, Session: &seam.ProviderSession{ProviderSessionID: "thread-1"}}, nil
		},
	}
	a := New("binding-1", transport, slog.Default())
	session, failure, raw := a.prepareSession(context.Background(), seam.DispatchRequest{Continuation: control}, nil)
	if raw != nil || failure != nil || session == nil || session.StandingInstructions == nil {
		t.Fatalf("session=%#v failure=%#v raw=%v", session, failure, raw)
	}
	if len(session.StandingInstructions.LegacyDefinitions) != 1 {
		t.Fatalf("returned state=%#v", session.StandingInstructions)
	}
	if len(transport.params) < 3 {
		t.Fatalf("provider params=%d", len(transport.params))
	}
	settings, ok := transport.params[2].(map[string]any)
	if !ok {
		t.Fatalf("settings params type=%T", transport.params[2])
	}
	mode, ok := settings["collaborationMode"].(map[string]any)
	if !ok {
		t.Fatalf("mode params type=%T", settings["collaborationMode"])
	}
	values, ok := mode["settings"].(map[string]any)
	if !ok || !strings.Contains(values["developer_instructions"].(string), "AGENT_A119_LEGACY") {
		t.Fatalf("attributed settings=%#v", values)
	}
}
