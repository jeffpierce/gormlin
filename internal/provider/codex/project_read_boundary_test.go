package codex

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type projectVersionTransport struct {
	Transport
	version string
}

func (t projectVersionTransport) ServerUserAgent() string { return "gormlin/" + t.version }

func TestProjectThreadPolicyRequiresObservedSupportedVersion(t *testing.T) {
	req := seam.DispatchRequest{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		ProjectReadBoundary: &seam.ProjectReadBoundary{Root: t.TempDir()}}
	for _, test := range []struct{ version, cause string }{
		{"0.173.0-alpha.4.1", "codex_version_too_old"},
		{"0.174.0-alpha.1", "codex_version_too_old"},
		{"0.174.0", ""},
		{"0.175.0-alpha.1", ""},
		{"unknown", "codex_version_unqualified"},
	} {
		t.Run(test.version, func(t *testing.T) {
			policy, failure := projectThreadPolicyFor(req, projectVersionTransport{version: test.version}, nil)
			if test.cause == "" {
				if policy == nil || failure != nil {
					t.Fatalf("expected a profile, got %v, %v", policy, failure)
				}
			} else if policy != nil || failure == nil || failure.UnderlyingCause.Type != test.cause {
				t.Fatalf("expected %s, got %v, %v", test.cause, policy, failure)
			}
		})
	}
}

func TestProjectThreadPolicyQualifiesExactProfileAndWorkspace(t *testing.T) {
	root := t.TempDir()
	denied := filepath.Join(root, "fixture")
	req := seam.DispatchRequest{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		ProjectReadBoundary: &seam.ProjectReadBoundary{Root: root, Added: []string{t.TempDir()},
			Denied: []seam.ProjectDeniedPath{{Path: denied, Class: "cloud_credentials"}}}}
	policy, failure := projectThreadPolicyFor(req, projectVersionTransport{version: "0.174.0"}, nil)
	if failure != nil {
		t.Fatal(failure)
	}
	params := map[string]any{"sandbox": "workspace-write", "config": map[string]any{"retained": true}}
	policy.apply(params)
	cfg := params["config"].(map[string]any)
	fs := cfg["permissions"].(map[string]any)[policy.id].(map[string]any)["filesystem"].(map[string]any)
	if params["sandbox"] != nil || params["permissions"] != policy.id || params["approvalPolicy"] != "never" ||
		cfg["retained"] != true || fs[":root"] != "deny" || fs[denied] != "deny" || fs[req.ProjectReadBoundary.Added[0]] != "read" {
		t.Fatalf("unbounded Project request: %v", params)
	}
	response := func(id string, roots []string) json.RawMessage {
		raw, err := json.Marshal(map[string]any{
			"activePermissionProfile": map[string]string{"id": id, "extends": ":workspace"},
			"runtimeWorkspaceRoots":   roots, "thread": map[string]string{"id": "fixture"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if err := policy.qualify(context.Background(), methodThreadResume, response(policy.id, []string{root})); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []json.RawMessage{
		response(":workspace", []string{root}),
		response(policy.id, []string{root, t.TempDir()}),
	} {
		if failure := policy.qualify(context.Background(), methodThreadResume, raw); failure == nil || failure.UnderlyingCause.Type != "project_profile_unconfirmed" {
			t.Fatalf("unqualified resume admitted: %s", raw)
		}
	}
}
