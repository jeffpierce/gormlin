package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type projectVersionTransport struct {
	Transport
	version string
	files   []string
	ended   chan struct{}
}

func (t projectVersionTransport) ServerUserAgent() string          { return "gormlin/" + t.version }
func (t projectVersionTransport) LaunchedFiles() ([]string, error) { return t.files, nil }
func (t projectVersionTransport) Ended() <-chan struct{}           { return t.ended }

type projectStartTransport struct {
	projectVersionTransport
	params map[string]any
}

func (t *projectStartTransport) Do(_ context.Context, method string, params any) (json.RawMessage, error) {
	if method != methodThreadStart {
		return nil, nil
	}
	t.params = params.(map[string]any)
	return json.Marshal(map[string]any{
		"activePermissionProfile": map[string]any{"id": t.params["permissions"], "extends": ":workspace"},
		"runtimeWorkspaceRoots":   t.params["runtimeWorkspaceRoots"],
		"thread":                  map[string]string{"id": "fixture"},
	})
}

func TestProjectThreadStartsWithSavedFileGrant(t *testing.T) {
	scratchGitHome(t)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	root, folder, allowed := t.TempDir(), t.TempDir(), t.TempDir()
	file, glob := filepath.Join(folder, "approved.txt"), filepath.Join(folder, "literal[1].txt")
	for _, path := range []string{file, glob} {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const agent = "fixture-agent"
	rule := func(path string, level seam.PermissionLevel) seam.PermissionRule {
		return seam.PermissionRule{Subject: "fs.read", Agent: agent, Scope: "path:" + path, Level: level}
	}
	missing := filepath.Join(folder, "missing")
	denied := filepath.Join(allowed, "protected.txt")
	boundary, err := credentialpaths.ProjectBoundary(root, []seam.PermissionRule{
		rule(folder, seam.PermissionAsk),
		// Always allow on the Ask card stores the read call's exact scope.
		rule(file, seam.PermissionAlwaysAllow),
		rule(glob, seam.PermissionAlwaysAllow),
		rule(missing, seam.PermissionAlwaysAllow),
		rule("relative-grant", seam.PermissionAlwaysAllow),
		rule(allowed, seam.PermissionAlwaysAllow),
	}, agent, credentialpaths.Sources{EnrolledFiles: func() ([]string, error) { return []string{denied}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	transport := &projectStartTransport{projectVersionTransport: projectVersionTransport{version: "0.174.0"}}
	req := seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		Continuation:   &seam.ContinuationControl{Decision: seam.ContinuationDecision{Mode: seam.ContinuationEmpty}}}
	hostMCP := &hostMCPOperation{log: log}
	defer hostMCP.release()
	session, failure, err := New("binding", transport, log).prepareSession(t.Context(), req, hostMCP)
	if err != nil || failure != nil || session == nil || session.ProviderSessionID != "fixture" {
		t.Fatalf("session=%#v failure=%#v err=%v", session, failure, err)
	}
	params := transport.params
	cfg := params["config"].(map[string]any)
	filesystem := cfg["permissions"].(map[string]any)[params["permissions"].(string)].(map[string]any)["filesystem"].(map[string]any)
	canonicalAllowed, err := filepath.EvalSymlinks(allowed)
	if err != nil {
		t.Fatal(err)
	}
	canonicalFile, err := filepath.EvalSymlinks(file)
	if err != nil {
		t.Fatal(err)
	}
	if filesystem[":root"] != "deny" || filesystem[denied] != "deny" || filesystem[canonicalAllowed] != "read" ||
		filesystem[filepath.Dir(canonicalFile)] != nil || filesystem[filepath.Join(filepath.Dir(canonicalFile), "literal[1].txt")] != nil {
		t.Fatalf("unexpected filesystem profile: %v", filesystem)
	}
	if filesystem[canonicalFile] != "read" {
		t.Fatalf("missing exact-file grant: %v", filesystem)
	}
	for _, want := range []string{"missing", "relative-grant", "literal[1].txt", "path cannot be encoded as a literal Codex filesystem rule"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing receipt detail %q in %s", want, &logs)
		}
	}
}

func TestProjectThreadPolicyRequiresObservedSupportedVersion(t *testing.T) {
	scratchGitHome(t)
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
	scratchGitHome(t)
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
