package palace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Causes the memory operator reports for a database it cannot serve or a memory
// that is not there. Each is the TypedError UnderlyingCause.Type and the logged
// cause, so the caller's message and the log line name the same decision.
const (
	causeDatabaseNotCatalogued = "database_not_catalogued"
	causeSnapshotFileMissing   = "snapshot_file_missing"
	causeSnapshotOpenFailed    = "snapshot_open_failed"
	causeSnapshotUnreadable    = "snapshot_unreadable"
	causeCatalogUnavailable    = "catalog_unavailable"
	causeMemoryNotFound        = "memory_not_found"
)

// errDatabaseNotCatalogued and errCatalogUnavailable are what
// readExistingEngineLocked returns for the two refusals that precede any file
// access, so a caller can tell them from a file that is missing or unreadable.
var (
	errDatabaseNotCatalogued = errors.New("named Palace database is not catalogued")
	errCatalogUnavailable    = errors.New("Palace catalog is unavailable")
)

// memoryDatabaseError turns a readExistingEngineLocked failure into the typed
// error the caller sees, naming which of absent / file missing / in use /
// corrupt it was, and logs the same cause with the underlying error text. The
// code stays ERR-ROUTE-UNAVAILABLE; only the message and cause were blank before.
func (s *Store) memoryDatabaseError(commandID, database, action string, id int64, err error) error {
	cause, message := causeSnapshotUnreadable, fmt.Sprintf("database %q is catalogued but its snapshot or journal is unreadable (corrupt or inconsistent)", database)
	var pathErr *fs.PathError
	switch {
	case errors.Is(err, errDatabaseNotCatalogued):
		cause, message = causeDatabaseNotCatalogued, fmt.Sprintf("database %q does not exist", database)
	case errors.Is(err, errCatalogUnavailable):
		cause, message = causeCatalogUnavailable, "the Palace catalog is unavailable"
	case errors.Is(err, os.ErrNotExist):
		cause, message = causeSnapshotFileMissing, fmt.Sprintf("database %q is catalogued but its snapshot file is missing", database)
	case errors.Is(err, os.ErrPermission), errors.As(err, &pathErr):
		cause, message = causeSnapshotOpenFailed, fmt.Sprintf("database %q is catalogued but its snapshot or journal could not be opened (in use by another process or permission denied)", database)
	}
	s.memoryDiagnostic("error", commandID, database, action, id, "", "", "unavailable", cause+": "+err.Error())
	typed := memoryError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, message, cause).(seam.TypedError)
	typed.CauseType = seam.RefusalTargetNotFound
	if cause != causeDatabaseNotCatalogued && cause != causeSnapshotFileMissing {
		typed.CauseType = seam.RefusalUnclassified
	}
	return typed
}

// memoryNotFound is a well-formed request naming a memory id that has no row.
// It is not ERR-GENERATION-STALE: nothing changed, the id is not there.
func memoryNotFound(database string, id int64) error {
	return memoryNotFoundWithCause(database, id, causeMemoryNotFound)
}

func memoryNotFoundWithCause(database string, id int64, cause string) error {
	message := fmt.Sprintf("memory %d does not exist", id)
	if database != "" {
		message += " in " + database
	}
	typed := memoryError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, cause).(seam.TypedError)
	typed.CauseType = seam.RefusalTargetNotFound
	return typed
}

// stampMemoryNotFound adds the database to a memory_not_found raised below the
// level that knows it (the candidate save/delete helpers take only the snapshot).
func stampMemoryNotFound(err error, database string, id int64) error {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == causeMemoryNotFound {
		return memoryNotFound(database, id)
	}
	return err
}
