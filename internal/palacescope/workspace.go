// Package palacescope resolves one captured workspace profile and explicit
// role overlays for every Palace bootstrap caller. It has no toolface or host
// dependencies, so bridge, tool and automatic-context callers share one route.
package palacescope

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"go.yaml.in/yaml/v3"
)

const maxWorkspaceScopeBytes = 64 << 10

type WorkspaceBootstrapRoute struct {
	Request          seam.PalaceBootstrapRequest
	ResolvedScope    seam.PalaceBootstrapScope
	PersonalDatabase string
	Status           string
	ScopeResolved    bool
}

type scopeResolver interface {
	ResolveBootstrapScope(context.Context, seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error)
}

type workspaceScopeFile struct {
	Profile  string `yaml:"profile"`
	Personal string `yaml:"personal"`
	Shared   string `yaml:"shared"`
	About    string `yaml:"about"`
	Project  string `yaml:"project"`
	Sessions string `yaml:"sessions"`
	Handoff  string `yaml:"handoff"`
}

// ResolveWorkspaceBootstrap applies one precedence rule everywhere:
// workspace profile/scopes establish the baseline, an explicitly supplied
// profile selects the baseline instead, and explicit role names override only
// those roles. A captured personal identity database fills only personal.
func ResolveWorkspaceBootstrap(ctx context.Context, root string, bootstrap seam.PalaceBootstrapService,
	explicit seam.PalaceBootstrapRequest, explicitPersonal string) (WorkspaceBootstrapRoute, error) {
	route, err := ResolveWorkspaceBootstrapUnresolved(root, explicit, explicitPersonal)
	if err != nil {
		return route, err
	}
	request := route.Request
	if !BootstrapRequestHasRoute(request) {
		return route, nil
	}
	if request.Profile == "" {
		route.ScopeResolved = true
		return route, nil
	}
	resolver, ok := bootstrap.(scopeResolver)
	if !ok {
		route.ScopeResolved = false
		return route, nil
	}
	resolved, err := resolver.ResolveBootstrapScope(ctx, request)
	if err != nil {
		route.Status = "workspace_route_invalid"
		route.PersonalDatabase = ""
		route.ResolvedScope = seam.PalaceBootstrapScope{}
		return route, err
	}
	route.ResolvedScope = resolved
	if request.Scope != nil {
		route.ResolvedScope = overlay(route.ResolvedScope, request.Scope)
	}
	if route.ResolvedScope.Personal == "" && explicitPersonal != "" {
		route.ResolvedScope.Personal = explicitPersonal
		if route.Request.Scope == nil {
			route.Request.Scope = &seam.PalaceBootstrapScope{}
		}
		route.Request.Scope.Personal = explicitPersonal
	}
	route.PersonalDatabase = route.ResolvedScope.Personal
	route.ScopeResolved = true
	return route, nil
}

func BootstrapRequestHasRoute(request seam.PalaceBootstrapRequest) bool {
	if request.Profile != "" {
		return true
	}
	if request.Scope == nil {
		return false
	}
	return request.Scope.Personal != "" || request.Scope.Shared != "" || request.Scope.About != "" ||
		request.Scope.Project != "" || request.Scope.Sessions != "" || request.Scope.Handoff != ""
}

func loadWorkspaceScope(root string) (workspaceScopeFile, bool, error) {
	if strings.TrimSpace(root) == "" {
		return workspaceScopeFile{}, false, nil
	}
	f, err := os.Open(filepath.Join(root, ".palace.toon"))
	if errors.Is(err, os.ErrNotExist) {
		return workspaceScopeFile{}, false, nil
	}
	if err != nil {
		return workspaceScopeFile{}, false, workspaceError("open", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxWorkspaceScopeBytes+1))
	if err != nil {
		return workspaceScopeFile{}, true, workspaceError("read", err)
	}
	if len(raw) > maxWorkspaceScopeBytes {
		return workspaceScopeFile{}, true, workspaceError("validate", errors.New("workspace .palace.toon exceeds 64 KiB"))
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
	decoder.KnownFields(true)
	var config workspaceScopeFile
	if err := decoder.Decode(&config); err != nil {
		return workspaceScopeFile{}, true, workspaceError("parse", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return workspaceScopeFile{}, true, workspaceError("validate", errors.New("workspace .palace.toon contains multiple documents"))
		}
		return workspaceScopeFile{}, true, workspaceError("parse", err)
	}
	if strings.TrimSpace(config.Profile) != config.Profile {
		return workspaceScopeFile{}, true, workspaceError("validate", errors.New("workspace .palace.toon profile has surrounding whitespace"))
	}
	return config, true, nil
}

func (c workspaceScopeFile) scope() seam.PalaceBootstrapScope {
	return seam.PalaceBootstrapScope{Personal: c.Personal, Shared: c.Shared, About: c.About,
		Project: c.Project, Sessions: c.Sessions, Handoff: c.Handoff}
}

func overlay(base seam.PalaceBootstrapScope, next *seam.PalaceBootstrapScope) seam.PalaceBootstrapScope {
	if next == nil {
		return base
	}
	if next.Personal != "" {
		base.Personal = next.Personal
	}
	if next.Shared != "" {
		base.Shared = next.Shared
	}
	if next.About != "" {
		base.About = next.About
	}
	if next.Project != "" {
		base.Project = next.Project
	}
	if next.Sessions != "" {
		base.Sessions = next.Sessions
	}
	if next.Handoff != "" {
		base.Handoff = next.Handoff
	}
	return base
}

func nonemptyScope(scope seam.PalaceBootstrapScope) *seam.PalaceBootstrapScope {
	if scope == (seam.PalaceBootstrapScope{}) {
		return nil
	}
	return &scope
}
