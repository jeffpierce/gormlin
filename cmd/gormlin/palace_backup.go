package main

// palace_backup.go — W-native; no quarry provenance. The composition root's one
// wiring of the Palace backup surface (contracts/catalog/palace-backup.v1.md),
// shared by the windowed path (window_normal_palace.go) and the headless path
// (headless.go), the same rule palace_recall.go, palace_crosslink.go,
// palace_maintenance.go and palace_similarity.go follow.
//
// It closes the gap docs/claude-code-palace-2e-result-2026-09-22.md records twice:
// under the authority-maintenance verdict, "palace.backup **is** implemented (1859
// lines) but has zero runtime consumer"; and under "Autonomous work still open",
// "Backup wiring owner: add a bridge route, CLI path, or tool family for
// gormlin.palace.backup.mutate/list/verify.v1". The copier, the receipts, the two
// digests and the rehearsal were all landed and tested; nothing in the product could
// call them, which is why the backup-receipt repair gate
// (palace-authority-maintenance.v1.md, contradiction 8) had no way to be satisfied
// and why the witness step's backup rehearsal was blocked on "needs wiring".
//
// ★ THERE IS NO CONSTRUCTOR HERE, AND THERE MUST NOT BE. "The canonical Go
// definitions are internal/seam/palace_backup.go (wire types and
// PalaceBackupService) and internal/palace/backup.go with its leaf files. The Store
// implements the service directly at compile time; no second writer, no alternate
// copier, no SQLite mirror of any artifact or receipt." So this file's whole job is
// to HOLD the Store as that interface and hand it to the two consumers the contract
// names. A composition root that built something here would be the second writer the
// contract forbids.
//
// ★ WHY THAT STILL NEEDS A FILE. The Store is a *palacestore.Store, and every
// consumer field is an INTERFACE. Assigning a nil store into one produces a non-nil
// interface holding a nil pointer: MountFamilies would report palace_backup
// available, the bridge route would pass its own nil check, and the first call would
// panic instead of the face reporting the family unavailable and the route refusing
// capability-not-wired. backupService() below is that guard, and it is the same
// guard palace_recall.go's recallService() exists for.
//
// ★ WHAT IS PENDING JEFF AND IS NOT DECIDED HERE. Ruling 16 — a new
// `_gormlin-backup.gob` beside the store's own files versus a separate backup
// directory — is an ADR-0002 storage-shape question. The default until ruled is the
// sibling `backups/` directory, and it is implemented behind ONE function inside the
// backup leaf (internal/palace/backup_ledger.go's backupLedgerPath, which
// backupSetDir sits beside), so the later ruling changes that one function and
// nothing out here. This file therefore passes no path, names no directory and
// carries no default of its own: a composition root that named the directory would
// be a second place the ruling has to land. The receipt below reports the two rules
// an operator needs to know before running the command — restore is rehearsal-only
// (ruling 15) and a set is per command (ruling 19) — because those decide what the
// command will and will not do to live bytes.

import (
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacebackup "github.com/jeffpierce/gormlin/internal/tools/palacebackup"
)

// palaceBackupWiring is the backup half of one open Palace store. A zero value is a
// valid unwired state — no Palace store, therefore no backup — and the field is
// nil-safe at every consumer: the bridge routes refuse capability-not-wired and the
// tool family is reported unavailable at bring-up, never an empty set list.
//
// service is held as the seam INTERFACE for the reason stated in the file header.
type palaceBackupWiring struct {
	service seam.PalaceBackupService
}

// composePalaceBackup holds one open Palace store as its backup service. A nil store
// yields the zero value: a host with no configured Palace directory is a real state,
// and reporting it is better than handing consumers an interface over nothing.
func composePalaceBackup(palace *palacestore.Store, log *slog.Logger) palaceBackupWiring {
	if palace == nil {
		return palaceBackupWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	out := palaceBackupWiring{service: palace}
	// The receipt an operator reads to know this host can take a backup, verify one,
	// list the sets and rehearse a restore — and what those commands will not do —
	// without reading source. The three rulings are reported as the facts they are:
	// v1 restore never writes over live bytes, one command makes one set with one
	// receipt, and nothing is ever deleted or pruned.
	log.Info("palace backup receipt", "module", string(seam.ModulePalaceBackup), "receipt", true,
		"stage", "backup-wiring", "backup_wired", out.service != nil,
		"tool_family", toolspalacebackup.FamilyName,
		"actions", "backup,restore,rehearse,list,verify",
		"restore_mode", "rehearsal-only", "set_scope", "per-command", "prune", "never",
		"ledger_shape", "pending-ruling-16-default-sibling-backups-dir")
	return out
}

// backupService is the palace_backup family's and the bridge routes' dependency, or
// nil when no Palace store was opened. See the file header for the typed-nil failure
// it exists to avoid.
func (w palaceBackupWiring) backupService() seam.PalaceBackupService {
	if w.service == nil {
		return nil
	}
	return w.service
}

// registerBackupTool mounts the palace_backup agent tool on one registry. The
// contract's Consumers paragraph names "the Admin Palace backup view, the
// palace_backup agent tool, and the local HTTP/MCP face".
//
// It lives here beside the one place the service is held for the same reason
// registerRecallTool lives in palace_recall.go, and it reports the same two facts
// separately: a service existing and a registration having happened. A nil registry
// registers nothing and is not a failure — the headless path has no agent registry
// and reaches the same family through toolface.FamilyDeps.Backup, which is the path
// the contract's own witness plan runs on.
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
