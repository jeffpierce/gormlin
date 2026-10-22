package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/folderpicker"
	"github.com/jeffpierce/gormlin/internal/onboardingworkspace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func (w *windowStartup) composeWorkspaceChooser(d windowDeps) seam.WorkspaceChooser {
	return onboardingworkspace.New(w.ctx, w.surface.Endpoint.PrincipalID, func(ctx context.Context) (uint64, workspace.Root, error) {
		snapshot, err := d.configAuthority.Read(ctx)
		if err != nil {
			return 0, workspace.Root{}, err
		}
		root := workspace.Root{Path: d.workspaceRoot, Source: d.workspaceSource}
		if snapshot.Config.Tools.WorkspaceRoot != "" {
			root = workspace.Root{Path: snapshot.Config.Tools.WorkspaceRoot, Source: workspace.SourceOverride}
		}
		return snapshot.Revision, root, nil
	}, func(ctx context.Context, initial string) (string, bool, error) {
		return folderpicker.Choose(ctx, w.sh.HWND(), initial)
	}, w.log)
}
