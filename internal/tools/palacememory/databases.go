// databases.go — W-native; no quarry provenance header, because no quarry file
// ports here. The quarry PRECEDENT for this action is
// contracts/prior/tool-consolidation-contract.json leaf 17: `palace.databases`,
// baseline tool `palace_databases`, consolidated to target tool `palace` action
// `databases`, risk `read`, resource `palace_database_record`, faces `runner`
// and `http_mcp` — i.e. the enumeration this family is the W home for.
//
// Why it exists: palace-tool-face.v1.md's witness plan opens with a
// list-databases leg, and
// docs/claude-code-palace-witness-r77-2026-09-21.md records it as independently
// gapped — "no mounted family exposes a list-databases action; `Store.Databases`
// is not tool-face-reachable even when the face is up". A caller reaching the
// face can now enumerate the catalog instead of having to be told the names.
//
// OWNERSHIP NOTE (contradiction reported, not reinterpreted):
// palace-memory-operator.v1.md:13-14 enumerates this tool's actions as
// "query/get/save/delete"; this file makes the served set five.
// palace-tool-face.v1.md carries the one-line amendment naming the action it
// needs, and the memory-operator owner still owns that action list and has to
// name `databases` in it.
//
// Ruling 58 (prime, 2026-09-22) settled the ownership question this header used
// to hold open: ruling 50's reserved scope is the TOOLS CORE only —
// internal/tools/policy.go, internal/tools/registry.go and the standingagent
// package — and "family leaves under internal/tools/<family>/ belong to that
// family's contract owner", with this file's edits confirmed as standing. No
// file of that core is touched here.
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
// palace-memory-operator.v1.md's wire port with several implementers, and
// enumeration is not something every memory service can answer. *palace.Store
// satisfies this (store.go's Databases), and a service that does not is reported
// unavailable rather than failing at some later, less obvious point.
type CatalogService interface {
	Databases(context.Context) ([]seam.PalaceDatabase, string, error)
}

// databasesResult is the catalog as served: the catalogued names with their
// description and creation time, the configured default, and the count. Marked
// untrusted data like every other result from this family, because a database
// description is operator/agent-authored text.
type databasesResult struct {
	Databases                  []seam.PalaceDatabase `json:"databases"`
	DefaultDatabase            string                `json:"default_database"`
	EffectiveDatabase          string                `json:"effective_database,omitempty"`
	EffectiveDatabaseSource    string                `json:"effective_database_source"`
	EffectiveDatabaseAvailable bool                  `json:"effective_database_available"`
	Total                      int                   `json:"total"`
	Provenance                 provenance            `json:"provenance"`
	UntrustedData              bool                  `json:"untrusted_data"`
}

// listDatabases answers the catalog read. An unreadable catalog is
// ERR-ROUTE-UNAVAILABLE through the family's own serviceError mapping, never an
// empty list: "empty success differs from unavailable/corrupt database"
// (palace-memory-operator.v1.md:21) holds for the catalog too.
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
		Total: len(entries), Provenance: provenance{Database: effective}, UntrustedData: true})
}
