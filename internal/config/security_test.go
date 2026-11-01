package config

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSecurityPatchValidatesAndApplies(t *testing.T) {
	section := seam.SecurityConfig{
		Permissions: []seam.PermissionRule{{Subject: "exec.run", Agent: "*", Scope: "*", Level: seam.PermissionAsk}},
		Sandboxes:   []seam.AgentSandbox{{Agent: "worker", Mode: seam.SandboxContainer, Image: "alpine:3"}},
		Egress:      []seam.AgentEgress{{Agent: "worker", Mode: seam.EgressAllowlist, Allow: []string{"example.com"}}},
	}
	updated, err := applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{Security: &section}})
	if err != nil || len(updated.Security.Permissions) != 1 || updated.Security.Egress[0].Allow[0] != "example.com" {
		t.Fatalf("valid section should apply: %+v %v", updated.Security, err)
	}
	section.Egress[0].Allow[0] = "mutated"
	if updated.Security.Egress[0].Allow[0] != "example.com" {
		t.Fatal("the stored section must not alias the caller's slices")
	}
	bad := map[string]seam.SecurityConfig{
		"duplicate rule":     {Permissions: []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "*", Level: seam.PermissionDeny}, {Subject: "fs", Agent: "*", Scope: "*", Level: seam.PermissionAsk}}},
		"conversation level": {Permissions: []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "*", Level: seam.PermissionAllowConversation}}},
		"relative path":      {Permissions: []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "path:relative/dir", Level: seam.PermissionAsk}}},
		"container no image": {Sandboxes: []seam.AgentSandbox{{Agent: "a", Mode: seam.SandboxContainer}}},
		"empty allowlist":    {Egress: []seam.AgentEgress{{Agent: "a", Mode: seam.EgressAllowlist}}},
	}
	for name, section := range bad {
		section := section
		if _, err := applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{Security: &section}}); err == nil {
			t.Errorf("%s should be refused", name)
		}
	}
}

func TestSecurityEditSummaryNamesTheChange(t *testing.T) {
	before := seam.SecurityConfig{Permissions: []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "*", Level: seam.PermissionDeny}}}
	after := seam.SecurityConfig{Permissions: []seam.PermissionRule{{Subject: "fs", Agent: "*", Scope: "*", Level: seam.PermissionAlwaysAllow}}}
	summary := SecurityEditSummary(before, after)
	if !strings.Contains(summary, "deny => always_allow") {
		t.Fatalf("summary should show the level change: %q", summary)
	}
}
