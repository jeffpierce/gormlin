package codex

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// These fixtures inspect approval decisions only. No native file operation,
// command, provider process, or approval executor is invoked.
func TestNativeProtectedPathParity(t *testing.T) {
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		filepath.Join(root, "synthetic.txt"),
		filepath.Join(root, ".git", "config"),
		filepath.Join(root, ".GIT", "hooks", "pre-commit"),
		filepath.Join(root, "..", "outside.txt"),
	} {
		host := (tools.TierPolicy{}).Decide(context.Background(), tools.Origin{
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
			WorkspaceRoots: []string{root},
		}, "fs", "write", tools.Resource{Kind: "path", Primary: target})
		for _, method := range []string{appserver.ReqFileChangeApproval, appserver.ReqApplyPatchApproval} {
			for _, params := range []any{
				map[string]any{"fileChanges": map[string]any{target: map[string]any{"type": "add", "content": "synthetic"}}},
			} {
				raw, _ := json.Marshal(params)
				v := decideNativeApproval(seam.PermissionTierProject, root, method, raw)
				if v.grant != host.Allow {
					t.Fatalf("native %s target %q = %+v; host = %+v", method, target, v, host)
				}
				if v := decideNativeApproval(seam.PermissionTierFull, root, method, raw); !v.grant {
					t.Fatalf("full tier fenced: %+v", v)
				}
			}
		}
	}
}

func TestNativeMoveAndPermissionProtectedTargets(t *testing.T) {
	root, _ := filepath.Abs(".")
	source := filepath.Join(root, "synthetic.txt")
	protected := filepath.Join(root, ".git", "config")
	for _, change := range []any{
		map[string]any{"type": "update", "move_path": protected},
		map[string]any{"update": map[string]any{"move_path": protected}},
		map[string]any{"kind": map[string]any{"type": "update", "move_path": protected}},
	} {
		raw, _ := json.Marshal(map[string]any{"fileChanges": map[string]any{source: change}})
		v := decideNativeApproval(seam.PermissionTierProject, root, appserver.ReqApplyPatchApproval, raw)
		if v.grant || !strings.Contains(v.cause, "protected") {
			t.Fatalf("protected move granted or unexplained: %+v", v)
		}
	}
	for _, access := range []string{"read", "write", ""} {
		raw, _ := json.Marshal(map[string]any{"permissions": map[string]any{"fileSystem": map[string]any{
			"entries": []any{map[string]any{"access": access, "path": map[string]any{"type": "path", "path": protected}}},
		}}})
		v := decideNativeApproval(seam.PermissionTierProject, root, appserver.ReqPermissionsApproval, raw)
		if v.grant != (access == "read") {
			t.Fatalf("protected access %q: %+v", access, v)
		}
		if v := decideNativeApproval(seam.PermissionTierFull, root, appserver.ReqPermissionsApproval, raw); !v.grant {
			t.Fatalf("full permission request fenced: %+v", v)
		}
	}
}

func TestNativeMoveTargetsReachCustomAuthority(t *testing.T) {
	root, _ := filepath.Abs(".")
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	raw, _ := json.Marshal(map[string]any{"fileChanges": map[string]any{source: map[string]any{"type": "update", "move_path": target}}})
	called := false
	req := seam.DispatchRequest{HostTools: &seam.HostToolControl{NativeApproval: func(_ context.Context, r seam.NativeApprovalRequest) seam.NativeApprovalDecision {
		called = true
		if len(r.Paths) != 2 || r.Paths[0] != source || r.Paths[1] != target {
			t.Fatalf("custom authority omitted move target: %+v", r.Paths)
		}
		return seam.NativeApprovalDecision{}
	}}}
	if refused, reason := consultPermission(context.Background(), req, InboundMessage{Method: appserver.ReqApplyPatchApproval, Params: raw}); refused || !called {
		t.Fatalf("consultation refused=%v called=%v reason=%s", refused, called, reason)
	}
}

func TestNativeAggregateWriteGrantsStayProtected(t *testing.T) {
	root, _ := filepath.Abs(".")
	for _, fixture := range []struct {
		method string
		params any
	}{
		{appserver.ReqFileChangeApproval, map[string]any{"grantRoot": root}},
		{appserver.ReqApplyPatchApproval, map[string]any{"grantRoot": root}},
		{appserver.ReqPermissionsApproval, map[string]any{"permissions": map[string]any{"fileSystem": map[string]any{"write": []string{root}}}}},
		{appserver.ReqPermissionsApproval, map[string]any{"permissions": map[string]any{"fileSystem": map[string]any{"entries": []any{map[string]any{"access": "write", "path": map[string]any{"type": "path", "path": root}}}}}}},
	} {
		raw, _ := json.Marshal(fixture.params)
		v := decideNativeApproval(seam.PermissionTierProject, root, fixture.method, raw)
		if v.grant || !strings.Contains(v.cause, "protecting descendants") {
			t.Fatalf("aggregate grant bypassed protected descendants: %+v", v)
		}
		if v := decideNativeApproval(seam.PermissionTierFull, root, fixture.method, raw); !v.grant {
			t.Fatalf("full aggregate grant fenced: %+v", v)
		}
	}
}
