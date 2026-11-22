package palacememory

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// causeDatabaseNotCatalogued is internal/palace's UnderlyingCause.Type for a
// request naming a database that is not in the catalog.
const causeDatabaseNotCatalogued = "database_not_catalogued"

const maxListedDatabases = 30

// serviceErrorFor is serviceError plus, for an uncatalogued database, the names
// that are catalogued. The list is built here, not in the store, because which
// names a caller may see is this face's visibility rule (seam.PalaceVisible):
// a database the caller cannot see must not be named in a refusal either.
func serviceErrorFor(ctx context.Context, service seam.PalaceMemoryService, err error) error {
	mapped := serviceError(err)
	var typed seam.TypedError
	var out *Error
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != causeDatabaseNotCatalogued || !errors.As(mapped, &out) {
		return mapped
	}
	out.Message += catalogSuffix(ctx, service)
	return out
}

func catalogSuffix(ctx context.Context, service seam.PalaceMemoryService) string {
	catalog, ok := service.(CatalogService)
	if !ok {
		return ""
	}
	entries, _, err := catalog.Databases(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Palace uncatalogued-database refusal could not list the catalog", "module", "tools", "family", FamilyName, "error", err)
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if seam.PalaceVisible(ctx, entry.Name) {
			names = append(names, entry.Name)
		}
	}
	if len(names) == 0 {
		return " (no catalogued databases are visible to this caller)"
	}
	more := ""
	if len(names) > maxListedDatabases {
		more, names = ", and "+strconv.Itoa(len(names)-maxListedDatabases)+" more (see action=databases)", names[:maxListedDatabases]
	}
	return " (catalogued: " + strings.Join(names, ", ") + more + ")"
}
