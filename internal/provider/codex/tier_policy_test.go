package codex

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var testFullTier = seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}

func TestThreadPolicyMapping(t *testing.T) {
	cases := []struct {
		tier     seam.PermissionTier
		root     string
		approval string
		sandbox  string
		wantErr  bool
	}{
		{seam.PermissionTierPlan, "", "on-request", "read-only", false},
		{seam.PermissionTierProject, `C:\w`, "on-request", "workspace-write", false},
		{seam.PermissionTierProject, "", "", "", true},
		{seam.PermissionTierFull, "", "never", "danger-full-access", false},
		{"", "", "", "", true},
	}
	for _, c := range cases {
		got, err := threadPolicyFor(seam.ResolvedPermissionTier{Tier: c.tier}, c.root)
		if (err != nil) != c.wantErr || got.approval != c.approval || got.sandbox != c.sandbox {
			t.Fatalf("tier %q root %q: got %+v err=%v", c.tier, c.root, got, err)
		}
	}
}

func TestNativeApprovalByTier(t *testing.T) {
	root := t.TempDir()
	inside, _ := json.Marshal(map[string]any{"cwd": root})
	outside, _ := json.Marshal(map[string]any{"cwd": filepathOutside(root)})
	cases := []struct {
		tier   seam.PermissionTier
		method string
		params json.RawMessage
		grant  bool
	}{
		{seam.PermissionTierPlan, "item/commandExecution/requestApproval", inside, false},
		{seam.PermissionTierProject, "item/commandExecution/requestApproval", inside, true},
		{seam.PermissionTierProject, "item/commandExecution/requestApproval", outside, false},
		{seam.PermissionTierFull, "item/commandExecution/requestApproval", outside, true},
		{"", "item/commandExecution/requestApproval", inside, false},
	}
	for _, c := range cases {
		v := decideNativeApproval(c.tier, root, c.method, c.params)
		if v.grant != c.grant || (!v.grant && v.cause == "") {
			t.Fatalf("tier %q %s: %+v", c.tier, string(c.params), v)
		}
	}
}

func filepathOutside(root string) string { return root + "-elsewhere" }
