package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readDiagnosticToolFaces is the tool_faces diagnostics section, registered once
// per window. It reads the published composition's face set on every request, so
// a composition retried after a failure reports the faces that serve, never the
// closed set of the failed attempt. It owns neither a mirrored access table nor a
// second face lifecycle.
func (w *windowStartup) readDiagnosticToolFaces(context.Context) (seam.HostToolFacesDiagnostics, error) {
	w.mu.RLock()
	normal := w.normal
	if !w.published {
		normal = nil
	}
	w.mu.RUnlock()
	states := []seam.FaceState{}
	if normal == nil || normal.toolFace == nil {
		return seam.HostToolFacesDiagnostics{Composed: false, Faces: states}, nil
	}
	return seam.HostToolFacesDiagnostics{Composed: true, Faces: append(states, normal.toolFace.States()...)}, nil
}
