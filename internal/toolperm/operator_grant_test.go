package toolperm

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInheritedOperatorRuleCannotFallThroughToDefault(t *testing.T) {
	original := seam.PermissionRule{Agent: "owner", Scope: "*", Subject: "fs.write", Level: seam.PermissionAlwaysAllow}
	active := []seam.PermissionRule{original}
	a := &Authority{deps: Deps{Security: func() (seam.SecurityConfig, uint64) {
		return seam.SecurityConfig{Permissions: active}, 2
	}}}
	snapshot := seam.OperatorGrantSnapshot{StandingAgentID: "owner", ConversationID: "conversation", SecurityRules: []seam.PermissionRule{original}}
	req := Request{Agent: "child", ConversationID: "child-chat", Subjects: SubjectChain("fs", "write", "", "")}
	if v := a.EvaluateOperatorGrant(context.Background(), &snapshot, req); v.Outcome != Allow {
		t.Fatalf("unchanged rule: %+v", v)
	}
	active = nil
	if v := a.EvaluateOperatorGrant(context.Background(), &snapshot, req); v.Outcome != Deny || v.Source != "operator_grant_revoked" {
		t.Fatalf("removed rule admitted: %+v", v)
	}
}

func TestInheritedOperatorRuleCannotGainNewAutomaticPermission(t *testing.T) {
	old := seam.PermissionRule{Agent: "owner", Scope: "*", Subject: "fs.write", Level: seam.PermissionAsk}
	a := &Authority{deps: Deps{Security: func() (seam.SecurityConfig, uint64) {
		return seam.SecurityConfig{Permissions: []seam.PermissionRule{{Agent: "owner", Scope: "*", Subject: "fs.write", Level: seam.PermissionAlwaysAllow}}}, 2
	}}}
	snapshot := seam.OperatorGrantSnapshot{StandingAgentID: "owner", ConversationID: "conversation", SecurityRules: []seam.PermissionRule{old}}
	req := Request{Agent: "child", ConversationID: "child-chat", Subjects: SubjectChain("fs", "write", "", "")}
	if v := a.EvaluateOperatorGrant(context.Background(), &snapshot, req); v.Outcome != Ask {
		t.Fatalf("new rule widened earlier grant: %+v", v)
	}
}
