package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) readExecProjectBoundary(ctx context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
	if w == nil {
		return nil, errors.New("Project credential authority is starting")
	}
	w.mu.RLock()
	providers := w.providers
	w.mu.RUnlock()
	if providers == nil || providers.Credentials == nil {
		return nil, errors.New("Project credential authority is unavailable")
	}
	return projectBoundaryReader(w.d.configAuthority, w.d.cfg, providers)(ctx, root, agent)
}

// readNativeProjectBoundary is the boundary for a turn whose commands the
// provider runs itself, Codex for one.
func (w *windowStartup) readNativeProjectBoundary(ctx context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
	boundary, err := w.readExecProjectBoundary(ctx, root, agent)
	if err != nil {
		return nil, err
	}
	if err := protectNativeProject(newSandboxConfiner(w.d.configAuthority, w.d.cfg, w.log)); err != nil {
		return nil, err
	}
	return boundary, nil
}

func projectBoundaryReader(authority *config.Authority, fallback config.Config, providers *providerhost.Resources) func(context.Context, string, seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
	return func(ctx context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
		cfg := fallback
		if authority != nil {
			snapshot, err := authority.Read(ctx)
			if err != nil {
				return nil, err
			}
			cfg = snapshot.Config
		}
		sources := credentialpaths.Sources{DataRoot: cfg.DataRoot, CodexHome: cfg.CodexHome, ClaudeCredentialsPath: cfg.ClaudeCredentialsPath,
			HostPrograms: configuredHostPrograms(authority, fallback, slog.Default())}
		if providers != nil && providers.Credentials != nil {
			sources.EnrolledFiles = func() ([]string, error) { return providers.Credentials.FileLocators(ctx) }
		}
		return credentialpaths.ProjectBoundary(root, cfg.Security.Permissions, agent, sources)
	}
}
