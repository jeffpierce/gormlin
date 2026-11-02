package seam

import "context"

// PalaceBackupService takes a Palace backup. A backup is a copy of the Palace data
// directory (storage-four-homes-2026-10-27.md: "A backup is a copy of the data
// root"): there is one call shape, no manifest, no digests, no restore command.
// Restoring is copying the directory back while Gormlin is stopped. The Store
// implements this directly.
type PalaceBackupService interface {
	// Backup copies every Palace file into a new backups/<stamp>/ directory beside
	// the live files while no Palace write is in flight.
	Backup(ctx context.Context) (PalaceBackupResult, error)
	// BackupDatabases names every database the copy contains, for the face
	// access check: a backup reads the whole catalog.
	BackupDatabases(ctx context.Context) ([]string, error)
}

// PalaceBackupResult says where the copy went and how much was copied.
type PalaceBackupResult struct {
	Path    string `json:"path"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	SavedAt string `json:"saved_at"`
}
