package toolperm_test

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/toolperm"
)

func TestAgentRememberedTargetStaysExplicit(t *testing.T) {
	for _, choice := range []string{"Allow for this conversation", "Always allow"} {
		t.Run(choice, func(t *testing.T) {
			h := newHarness(t)
			a, err := toolperm.New(toolperm.Deps{Security: h.cfg.read, Questions: h.questions, Config: h.cfg})
			if err != nil {
				t.Fatal(err)
			}
			base := toolperm.Request{Agent: "agent-a", ConversationID: "conv-1", OperationID: "op-1", ToolCallID: "a"}
			go h.answer(t, choice)
			answer, err := a.AskForAgent(context.Background(), base, toolperm.AgentRequest{Subject: "palace_memory.delete", Scope: "palace_db:alpha"})
			if err != nil || !answer.Allowed {
				t.Fatalf("first answer: %+v %v", answer, err)
			}
			base.ToolCallID = "b"
			answer, err = a.AskForAgent(context.Background(), base, toolperm.AgentRequest{Subject: "palace_memory.delete", Scope: "palace_db:alpha"})
			if err != nil || answer.Remembered == "" {
				t.Fatalf("same scope not remembered: %+v %v", answer, err)
			}
			go h.answer(t, "Deny")
			base.ToolCallID = "c"
			answer, err = a.AskForAgent(context.Background(), base, toolperm.AgentRequest{Subject: "palace_memory.delete", Scope: "palace_db:beta"})
			if err != nil || answer.Allowed || answer.Remembered != "" {
				t.Fatalf("different scope inherited approval: %+v %v", answer, err)
			}
			if choice == "Always allow" {
				cfg, _ := h.cfg.read()
				if len(cfg.Permissions) != 1 || cfg.Permissions[0].Scope != "palace_db:alpha" {
					t.Fatalf("saved scope: %+v", cfg)
				}
			} else if grants := a.Grants(); len(grants) != 1 || grants[0].Scope != "palace_db:alpha" {
				t.Fatalf("grant scope: %+v", grants)
			}
		})
	}
}
