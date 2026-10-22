package ledger

import (
	"context"
	"database/sql"
	"fmt"
)

// OpenReadOnlyFile opens a Gormlin ledger file read-only for inspection,
// never through Open (which could change its journal mode). Other packages
// use it to read their own tables from a backup before a restore. The
// caller closes the handle.
func OpenReadOnlyFile(ctx context.Context, path string) (*sql.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := readHeaderApplicationID(path); err != nil {
		return nil, err
	}
	db, err := sql.Open(openSQLiteDriver, backupReadOnlyDSN(path))
	if err != nil {
		return nil, err
	}
	var applicationID int64
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&applicationID); err != nil {
		_ = db.Close()
		return nil, err
	}
	if applicationID != int64(openApplicationID) {
		_ = db.Close()
		return nil, fmt.Errorf("ledger: %q is not a Gormlin ledger (application_id=0x%08X)", path, applicationID)
	}
	return db, nil
}
