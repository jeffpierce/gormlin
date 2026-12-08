package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
		sources := credentialpaths.Sources{DataRoot: cfg.DataRoot, CodexHome: cfg.CodexHome, ClaudeCredentialsPath: cfg.ClaudeCredentialsPath}
		if providers != nil && providers.Credentials != nil {
			sources.EnrolledFiles = func() ([]string, error) { return providers.Credentials.FileLocators(ctx) }
		}
		return credentialpaths.ProjectBoundary(root, cfg.Security.Permissions, agent, sources)
	}
}
