package config_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDirectAlwaysAllowSecurityReceipt(t *testing.T) {
	var logs bytes.Buffer
	a, ctx := openStorage(t, &logs)
	rule := seam.PermissionRule{Subject: "fs.move", Agent: "*", Scope: "mcp_server:a", Level: seam.PermissionAsk}
	admin := seam.SecurityConfig{Permissions: []seam.PermissionRule{rule}}
	r, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "seed", Source: "admin", Patch: seam.ConfigPatch{Security: &admin}})
	if err != nil || r.Outcome != "applied" {
		t.Fatalf("admin: %+v %v", r, err)
	}
	logs.Reset()
	rule.Scope, rule.Level = "mcp_server:b", seam.PermissionAlwaysAllow
	edit := seam.AlwaysAllowEdit{Rules: []seam.PermissionRule{rule}, Stands: func([]seam.PermissionRule) bool { return true }}
	r, err = a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: "card", Source: "permission_card", Patch: seam.ConfigPatch{AlwaysAllow: &edit}})
	if err != nil || r.Outcome != "applied" || r.ResultingRevision == nil {
		t.Fatalf("card: %+v %v", r, err)
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if !strings.Contains(line, `"msg":"security settings committed"`) {
			continue
		}
		for _, field := range []string{`"receipt":true`, `"source":"permission_card"`, `"command_id":"card"`, fmt.Sprintf(`"resulting_revision":%d`, *r.ResultingRevision), `"rules":2`, `"sandboxes":0`, `"egress":0`} {
			if !strings.Contains(line, field) {
				t.Errorf("missing %s: %s", field, line)
			}
		}
		return
	}
	t.Fatal("missing committed security receipt for permission card")
}
