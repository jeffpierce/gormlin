// databases.go — Gormlin-native; nothing ported.
// The earlier implementation's PRECEDENT for this action is the consolidated
// `palace.databases` (baseline tool `palace_databases`, target tool `palace`
// action `databases`, risk `read`, resource `palace_database_record`) — i.e.
// the enumeration this family is the Gormlin home for.
//
// Why it exists: the witness plan opens with a list-databases leg, and no
// mounted family exposed a list-databases action; `Store.Databases` was not
// tool-face-reachable even when the face was up. A caller reaching the
// face can now enumerate the catalog instead of having to be told the names.
//
// OWNERSHIP NOTE: the memory operator's contract enumerates this tool's
// actions as "query/get/save/delete/edit/copy_forward"; this file makes the served set seven, so
// the memory-operator owner still owns that action list and has to name
// `databases` in it.
//
// Family leaves under internal/tools/<family>/ belong to that family's
// contract owner; the reserved scope is the TOOLS CORE only —
// internal/tools/policy.go, internal/tools/registry.go and the standingagent
// package. No file of that core is touched here.
//
// State: this action is a pure catalog read. It creates no database, opens no
// snapshot, touches no memory, and bumps no access counter.
package palacememory

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// CatalogService is the catalog half of the Palace store, kept as its own
// interface rather than widened into seam.PalaceMemoryService: that interface is
// the memory operator's wire port with several implementers, and
// enumeration is not something every memory service can answer. *palace.Store
// satisfies this (store.go's Databases), and a service that does not is reported
// unavailable rather than failing at some later, less obvious point.
type CatalogService interface {
	Databases(context.Context) ([]seam.PalaceDatabase, string, error)
}

// databasesResult is the catalog as served: the catalogued names with their
// description and creation time, the configured default, and the count.
type databasesResult struct {
	Databases                  []seam.PalaceDatabase `json:"databases"`
	DefaultDatabase            string                `json:"default_database"`
	EffectiveDatabase          string                `json:"effective_database,omitempty"`
	EffectiveDatabaseSource    string                `json:"effective_database_source"`
	EffectiveDatabaseAvailable bool                  `json:"effective_database_available"`
	Total                      int                   `json:"total"`
}

// listDatabases answers the catalog read. An unreadable catalog is
// ERR-ROUTE-UNAVAILABLE through the family's own serviceError mapping, never an
// empty list: "empty success differs from unavailable/corrupt database"
// holds for the catalog too.
func listDatabases(ctx context.Context, service seam.PalaceMemoryService) (tools.ToolResult, error) {
	catalog, ok := service.(CatalogService)
	if !ok {
		return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable,
			Message: "this Palace memory service cannot enumerate databases"}
	}
	entries, defaultDatabase, err := catalog.Databases(ctx)
	if err != nil {
		return tools.ToolResult{}, serviceError(err)
	}
	// A database the face cannot see (access none) is invisible, not merely
	// unreadable: drop it from the list, and blank the default if it is hidden.
	visible := make([]seam.PalaceDatabase, 0, len(entries))
	for _, entry := range entries {
		if seam.PalaceVisible(ctx, entry.Name) {
			visible = append(visible, entry)
		}
	}
	if defaultDatabase != "" && !seam.PalaceVisible(ctx, defaultDatabase) {
		defaultDatabase = ""
	}
	effective, source, available := defaultDatabase, "store_default", defaultDatabase != ""
	if personal := tools.PersonalPalaceDatabase(ctx); personal != "" {
		source, effective, available = "standing_agent_personal", "", false
		for _, entry := range visible {
			if entry.Name == personal {
				effective, available = personal, true
				break
			}
		}
	}
	// A catalogued-nothing store serves [], not null: a caller that decodes
	// the list should not have to special-case the empty catalog.
	entries = visible
	return boundedJSON(databasesResult{Databases: entries, DefaultDatabase: defaultDatabase,
		EffectiveDatabase: effective, EffectiveDatabaseSource: source, EffectiveDatabaseAvailable: available,
		Total: len(entries)})
}
