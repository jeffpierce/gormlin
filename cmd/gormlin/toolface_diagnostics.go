package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

// The diagnostics query reads the runtime itself on every request. It owns
// neither a mirrored access table nor a second face lifecycle.
func registerToolFaceDiagnostics(service *diaghost.Service, faces *toolface.FaceSet, log *slog.Logger) {
	if service == nil {
		return
	}
	err := service.RegisterToolFaces(func(context.Context) (seam.HostToolFacesDiagnostics, error) {
		states := []seam.FaceState{}
		if faces != nil {
			states = append(states, faces.States()...)
		}
		return seam.HostToolFacesDiagnostics{Composed: faces != nil, Faces: states}, nil
	})
	if err != nil {
		log.Error("tool face diagnostics source registration failed", "module", string(seam.ModulePalaceToolFace), "cause", err.Error())
	}
}
