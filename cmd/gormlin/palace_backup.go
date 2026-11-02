package main

// palace_backup.go - the composition root's one wiring of the Palace backup tool,
// shared by the windowed path (window_normal_palace.go) and the headless path
// (headless.go). A backup is a copy of the Palace data directory, taken by the
// Store itself (internal/palace/backup.go); this file only holds the Store as the
// seam interface and mounts the palace_backup agent tool.
//
// The Store is a *palacestore.Store while every consumer field is an interface:
// assigning a nil store into one gives a non-nil interface holding a nil pointer,
// so MountFamilies would report palace_backup available and the first call would
// panic. backupService() is that guard, the same one palace_recall.go's
// recallService() exists for.

import (
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacebackup "github.com/jeffpierce/gormlin/internal/tools/palacebackup"
)

// palaceBackupWiring is the backup half of one open Palace store. A zero value is
// a valid unwired state (no Palace store, therefore no backup).
type palaceBackupWiring struct {
	service seam.PalaceBackupService
}

// composePalaceBackup holds one open Palace store as its backup service.
func composePalaceBackup(palace *palacestore.Store, log *slog.Logger) palaceBackupWiring {
	if palace == nil {
		return palaceBackupWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	log.Info("palace backup receipt", "module", string(seam.ModulePalaceBackup), "receipt", true,
		"stage", "backup-wiring", "backup_wired", true, "tool_family", toolspalacebackup.FamilyName,
		"target", "backups/<timestamp>/ under the Palace directory")
	return palaceBackupWiring{service: palace}
}

// backupService is the palace_backup family's dependency, or nil when no Palace
// store was opened.
func (w palaceBackupWiring) backupService() seam.PalaceBackupService {
	if w.service == nil {
		return nil
	}
	return w.service
}

// registerBackupTool mounts the palace_backup agent tool on one registry. A nil
// registry registers nothing and is not a failure: the headless path has no agent
// registry and reaches the same family through toolface.FamilyDeps.Backup.
func (w palaceBackupWiring) registerBackupTool(registry *tools.Registry, log *slog.Logger) bool {
	if log == nil {
		log = slog.Default()
	}
	service := w.backupService()
	registered := registry != nil && service != nil
	if registered {
		toolspalacebackup.Register(registry, service)
	}
	log.Info("palace backup receipt", "module", string(seam.ModulePalaceBackup), "receipt", true,
		"stage", "backup-agent-tool", "tool_family", toolspalacebackup.FamilyName,
		"registered", registered, "service_wired", service != nil, "agent_registry", registry != nil)
	return registered
}
