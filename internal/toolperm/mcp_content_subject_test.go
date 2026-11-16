package toolperm_test

import (
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// Reading a server's instructions, prompts or resources answers to the rules
// for that server: a server the agent may not call may not be read either.
func TestServerContentReadsAnswerToTheServersRule(t *testing.T) {
	if got := toolperm.SubjectChain("mcp", "read_resource", "docs", ""); !slices.Equal(got, []string{"mcp.remote.docs", "mcp.read_resource", "mcp", "*"}) {
		t.Fatalf("chain = %v", got)
	}
	if got := toolperm.SubjectChain("mcp", "status", "", ""); !slices.Equal(got, []string{"mcp.status", "mcp", "*"}) {
		t.Fatalf("status chain changed: %v", got)
	}
	h := newHarness(t, seam.PermissionRule{Subject: "mcp.remote.docs", Agent: "*", Scope: "*", Level: seam.PermissionDeny})
	perms, err := toolperm.New(toolperm.Deps{Security: h.cfg.read, Questions: h.questions, Config: h.cfg})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"list_tools", "read_instructions", "list_prompts", "get_prompt", "list_resources", "list_resource_templates", "read_resource"} {
		denied := perms.Evaluate(toolperm.Request{Subjects: toolperm.SubjectChain("mcp", action, "docs", ""), Scopes: []string{"mcp_server:docs"}})
		other := perms.Evaluate(toolperm.Request{Subjects: toolperm.SubjectChain("mcp", action, "notes", ""), Scopes: []string{"mcp_server:notes"}})
		if denied.Outcome != toolperm.Deny || other.Outcome != toolperm.Allow {
			t.Errorf("%s: docs %s, notes %s", action, denied.Outcome, other.Outcome)
		}
	}
}
