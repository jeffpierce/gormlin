package main

// toolface_permissions.go — the toolperm authority on tool-face calls. The
// holder is created before the faces start and installed once the authority is
// composed (wireNormalPermissions), so a face call before that is denied with
// that cause. An Ask card goes to the face role's main conversation.

import (
	"context"
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// startFace starts the windowed faces with the late-bound permission holder.
func (n *windowNormal) startFace(d windowDeps, palace *palacestore.Store, index *palacestore.IndexService,
	side palaceComposition, log *slog.Logger) *toolface.FaceSet {
	n.facePermissions = toolface.NewFacePermissions()
	comp := windowFace(d, palace, index, side)
	comp.permissions = n.facePermissions
	return startToolFace(comp, log)
}

// installFacePermissions binds the composed authority to every face.
func (n *windowNormal) installFacePermissions(d windowDeps, perms *toolperm.Authority, risk tools.MCPRisk) {
	if n.facePermissions == nil {
		return
	}
	n.facePermissions.Install(perms, risk, func(ctx context.Context, role string) (seam.OpaqueID, error) {
		route, err := d.store.ReadAgentRoute(ctx, seam.OpaqueID(role))
		if err != nil {
			return "", err
		}
		return route.Target.ConversationID, nil
	})
}
