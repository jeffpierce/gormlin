package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveWorkspaceSelection uses message admission's actual workspace/config
// readers without creating an accepted operation. Jobs GUI creation rechecks
// the configuration and selector revisions in its own create writer.
func (a *Authority) ResolveWorkspaceSelection(ctx context.Context, conversationID seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error) {
	revision, settings, err := a.admissionConfiguration(ctx)
	if err != nil {
		return revision, seam.AcceptedWorkspace{}, err
	}
	selection, err := admittedWorkspace(ctx, settings, a.workspaceRoot, a.workspaceReader, conversationID)
	return revision, selection, err
}

func (a *Authority) admissionConfiguration(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
	if a.readAdmissionConfig != nil {
		return a.readAdmissionConfig(ctx)
	}
	revision, err := a.acceptanceRevision(ctx)
	if err != nil {
		return revision, a.generalSettings, err
	}
	settings := a.generalSettings
	if a.readGeneralSettings != nil {
		settings, err = a.readGeneralSettings(ctx)
	}
	return revision, settings, err
}
