package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const projectProfilePrefix = "gormlin-project"

type projectThreadPolicy struct {
	id, version string
	boundary    *seam.ProjectReadBoundary
	added       []string
	gitConfig   string
	selfStart   []string
	config      map[string]any
	log         *slog.Logger
}

func projectThreadPolicyFor(req seam.DispatchRequest, transport Transport, log *slog.Logger) (*projectThreadPolicy, *seam.TypedError) {
	if req.PermissionTier.Tier != seam.PermissionTierProject {
		return nil, nil
	}
	version := codexVersionOf(transport)
	if log == nil {
		log = slog.Default()
	}
	p := &projectThreadPolicy{version: version, boundary: req.ProjectReadBoundary, log: log.With("module", "provider.codex",
		"operation_id", req.Command.OperationID, "config_revision", req.Command.ConfigRevision, "receipt", true)}
	if !supportsProjectProfile(version) {
		cause := "codex_version_unqualified"
		if version != "" && version != "unrecognized" {
			cause = "codex_version_too_old"
		}
		return nil, p.refuse("preflight", cause, "Project access requires a Codex app-server reporting version 0.174.0 or newer.")
	}
	if p.boundary == nil || p.boundary.Root == "" {
		return nil, p.refuse("preflight", "project_boundary_unavailable", "The host could not supply the Project-mode read boundary.")
	}
	filesystem := map[string]any{":root": "deny", ":minimal": "read", ":tmpdir": "deny", ":slash_tmp": "deny"}
	if why := p.boundary.ReadOnly; why != nil {
		p.log.Warn("Codex Project turn reads its folder and writes nothing there", "project_root", p.boundary.Root,
			"cause_type", "project_read_only_"+why.Class, "cause", why.Message)
	}
	if req.Purpose == seam.PurposeContextCompaction || p.boundary.ReadOnly != nil {
		filesystem[":workspace_roots"] = map[string]string{".": "read"}
	} else if info, err := os.Lstat(filepath.Join(p.boundary.Root, ".git")); err != nil || info.IsDir() {
		// Codex keeps .git read-only unless a rule names it, and then nothing can
		// be committed. Gormlin's own Project commands write there too. The .git
		// file of a linked worktree stays as it is.
		filesystem[":workspace_roots"] = map[string]string{".git": "write"}
	}
	for _, path := range p.boundary.Added {
		if path == p.boundary.Root {
			continue
		}
		if !utf8.ValidString(path) || !literalCodexPath(path) {
			p.log.Warn("Codex Project read boundary skipped added path", "path", path,
				"cause", "path cannot be encoded as a literal Codex filesystem rule", "codex_version", version)
			continue
		}
		filesystem[path] = "read"
		p.added = append(p.added, path)
	}
	if slices.Contains(p.boundary.NoWrite, p.boundary.Root) {
		filesystem[":workspace_roots"] = map[string]string{".": "read"}
	}
	roots, _ := filesystem[":workspace_roots"].(map[string]string)
	if failure := p.closeProtected(filesystem, transport, roots["."] != "read"); failure != nil {
		return nil, failure
	}
	if failure := p.grantSelfStart(filesystem, transport); failure != nil {
		return nil, failure
	}
	environment := p.gitEnvironment(filesystem)
	// Resume can return a warm thread holding its original config. Use a
	// deterministic name per policy and verify Codex's reported profile.
	encoded, err := json.Marshal([]any{p.boundary.Root, filesystem, environment})
	if err != nil {
		return nil, p.refuse("preflight", "project_profile_encoding_failed", "The host could not encode the Project-mode Codex permission profile.")
	}
	p.id = fmt.Sprintf("%s-%x", projectProfilePrefix, sha256.Sum256(encoded))
	p.config = map[string]any{"permissions": map[string]any{p.id: map[string]any{
		"extends": ":workspace", "filesystem": filesystem,
	}}, "shell_environment_policy": map[string]any{"set": environment}, "projects": p.untrusted()}
	if runtime.GOOS == "windows" {
		// The unelevated Windows sandbox cannot enforce read denials. MXC can
		// enforce them without changing machine configuration or prompting.
		p.config["windows"] = map[string]any{"sandbox": "mxc"}
	}
	return p, nil
}

func threadWorkspace(req seam.DispatchRequest) string {
	if req.PermissionTier.Tier == seam.PermissionTierProject && req.ProjectReadBoundary != nil {
		return req.ProjectReadBoundary.Root
	}
	return req.WorkspaceRoot
}

func supportsProjectProfile(version string) bool {
	core, _, _ := strings.Cut(version, "+")
	core, _, prerelease := strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	var numbers [3]uint64
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return false
		}
		numbers[i] = n
	}
	return numbers[0] > 0 || numbers[1] > 174 || numbers[1] == 174 && (numbers[2] > 0 || !prerelease)
}

func (p *projectThreadPolicy) apply(params map[string]any) {
	if p == nil {
		return
	}
	delete(params, "sandbox")
	params["cwd"] = p.boundary.Root
	params["runtimeWorkspaceRoots"] = []string{p.boundary.Root}
	params["approvalPolicy"] = appserver.ApprovalNever
	params["permissions"] = p.id
	config, _ := params["config"].(map[string]any)
	if config == nil {
		config = make(map[string]any)
	}
	for key, value := range p.config {
		config[key] = value
	}
	params["config"] = config
}

func (p *projectThreadPolicy) qualify(ctx context.Context, method string, raw json.RawMessage) *seam.TypedError {
	if p == nil {
		return nil
	}
	var response struct {
		Active struct {
			ID      string `json:"id"`
			Extends string `json:"extends"`
		} `json:"activePermissionProfile"`
		RuntimeWorkspaceRoots []string `json:"runtimeWorkspaceRoots"`
		Thread                struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Thread.ID == "" ||
		response.Active.ID != p.id || response.Active.Extends != ":workspace" ||
		!slices.Equal(response.RuntimeWorkspaceRoots, []string{p.boundary.Root}) {
		return p.refuse(method, "project_profile_unconfirmed", "Codex did not confirm the requested Project-mode read boundary. The turn was refused.")
	}
	classes := make([]string, 0, len(p.boundary.Denied))
	for _, denied := range p.boundary.Denied {
		classes = append(classes, denied.Class)
	}
	slices.Sort(classes)
	p.log.InfoContext(ctx, "Codex Project read boundary applied", "method", method, "thread_id", response.Thread.ID,
		"project_root", p.boundary.Root, "added_roots", p.added, "denied_classes", slices.Compact(classes), "no_write", p.boundary.NoWrite,
		"git_config", p.gitConfig, "codex_files", p.selfStart, "codex_version", p.version, "profile", p.id)
	return nil
}

func (p *projectThreadPolicy) refuse(method, cause, message string) *seam.TypedError {
	p.log.Warn("Codex Project read boundary refused", "method", method, "cause_type", cause,
		"codex_version", p.version, "profile", p.id)
	return &seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseProvider,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.project_read", Type: cause, Message: message}}
}
