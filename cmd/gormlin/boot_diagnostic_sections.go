package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func registerBootDiagnostics(service *diaghost.Service, sessionID string, started time.Time, opened config.Config,
	sources []config.Source, gate Gate, db *ledger.Ledger, logsDir string) error {
	rootSource := ""
	for _, source := range sources {
		if source.Field == "DataRoot" {
			rootSource = source.From
		}
	}
	if err := service.RegisterSection(seam.DiagnosticsSession, func(context.Context) (any, error) {
		return map[string]any{"session_id": sessionID, "started_at": started, "session_mode": opened.SessionMode}, nil
	}); err != nil {
		return err
	}
	// These are paths actually opened by this process. Reading a newer config
	// data_root would claim a relocation which has not happened.
	return service.RegisterSection(seam.DiagnosticsBuild, diaghost.BuildSection(func(context.Context) (diaghost.BuildPaths, error) {
		return diaghost.BuildPaths{ReleaseDir: gate.ReleaseDir, DataRoot: opened.DataRoot,
			DataRootSource: rootSource, LedgerPath: db.Path(), LogDir: logsDir}, nil
	}))
}
