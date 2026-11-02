package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func registerBootDiagnostics(service *diaghost.Service, sessionID string, started time.Time, opened config.Config,
	sources []config.Source, gate Gate, db *homes.Homes, logsDir string) error {
	rootSource := ""
	for _, source := range sources {
		if source.Field == "DataRoot" {
			rootSource = source.From
		}
	}
	if err := service.RegisterSession(func(context.Context) (seam.HostSessionDiagnostics, error) {
		return seam.HostSessionDiagnostics{SessionID: sessionID, StartedAt: started, SessionMode: opened.SessionMode}, nil
	}); err != nil {
		return err
	}
	// These are paths actually opened by this process. Reading a newer config
	// data_root would claim a relocation which has not happened.
	return service.RegisterBuild(diaghost.BuildSection(func(context.Context) (diaghost.BuildPaths, error) {
		return diaghost.BuildPaths{ReleaseDir: gate.ReleaseDir, DataRoot: opened.DataRoot,
			DataRootSource: rootSource, LogDir: logsDir}, nil
	}))
}
