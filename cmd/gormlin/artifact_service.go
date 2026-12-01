package main

import (
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/artifactsvc"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsartifact "github.com/jeffpierce/gormlin/internal/tools/artifact"
)

// artifactService is the Artifacts surface behind gormlin.artifacts.*.v1. It
// reads the same records and objects the artifact tool writes (toolwiring.go
// builds the tool's store from the same two folders), and writes files to open
// outside the app only under <data>/artifact-open.
func artifactService(dataRoot string, log *slog.Logger) seam.ArtifactService {
	store := &toolsartifact.Store{
		Root:    filepath.Join(dataRoot, "artifact-records"),
		Objects: objects.Store{Root: filepath.Join(dataRoot, "objects")},
	}
	return artifactsvc.New(store, filepath.Join(dataRoot, "artifact-open"), nil, log)
}
