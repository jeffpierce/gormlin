package palace

// crosslink_follow.go — gormlin.palace.crosslink.follow.v1: the crosslink read
// surface's cross-database half (contracts/catalog/palace-port-manifest.v1.md
// row 301, split from crosslink_query.go at a function boundary for CLAUDE.md's
// 300-line bound; that file's header governs this one).
//
// W-native; no quarry provenance. The quarry resolves no foreign endpoint on its
// cross surface, so there is nothing here to port.
//
// The rules this file implements, from palace-crosslink.v1.md "Query, follow and
// face":
//
//   - "Follow resolves foreign endpoints through a ViewSet of at most 16
//     explicitly named databases, never enumerating the catalog, which is what
//     keeps it inside the r52 ruling: explicit scope only, no automatic injection
//     of unrelated memory." The scope comes from the request and nothing else;
//     the queried database must be named in it rather than being added silently,
//     because an implicitly injected database is exactly the read r52 forbids.
//   - "It returns bounded summaries, marks a missing endpoint missing, never
//     bumps access tracking, and carries every Generation and the crosslink
//     revision it was computed from."
//   - "An absent or unreadable endpoint database is an explicit refusal for that
//     endpoint, never an empty result presented as no crosslinks." AcquireViews
//     is all-or-nothing (ruling 7), so a named database that will not load
//     refuses the call with the seam's projection_unavailable cause; nothing here
//     can answer from a partial set.
//   - "A crosslink to a deleted memory or a deleted database becomes dangling, is
//     presented with that endpoint marked missing without inventing content, and
//     is repaired only by an explicit unlink." Missing and out_of_scope are
//     separate fields for that reason: a caller must be able to tell "I did not
//     ask about that database" from "that memory is gone".

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FollowCrosslinks lists the cross rows incident to one memory with every
// endpoint inside the explicitly named scope resolved to a bounded summary. The
// answer is Stamped: it is shaped from the set-scoped projection this call just
// rebuilt or confirmed, inside this one call (ruling 1).
func (s *crosslinkService) FollowCrosslinks(ctx context.Context, in seam.PalaceCrosslinkFollow) (seam.PalaceCrosslinkFollowPage, error) {
	started := time.Now()
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceCrosslinkFollowPage{}, err
	}
	limit, err := crosslinkPageLimit(in.Limit, in.Offset)
	if err != nil {
		s.readDiagnostic("crosslink_follow", in.Database, in.MemoryID, in.Databases, 0, 0, 0, started, err)
		return seam.PalaceCrosslinkFollowPage{}, err
	}
	scope, err := crosslinkFollowScope(in)
	if err != nil {
		s.readDiagnostic("crosslink_follow", in.Database, in.MemoryID, in.Databases, 0, 0, 0, started, err)
		return seam.PalaceCrosslinkFollowPage{}, err
	}
	view, err := s.projection.ensureCurrent(ctx, scope)
	if err != nil {
		s.readDiagnostic("crosslink_follow", in.Database, in.MemoryID, scope, 0, 0, 0, started, err)
		return seam.PalaceCrosslinkFollowPage{}, err
	}
	build, generations, builtScope := view.build, view.generations, view.scope
	matched := crosslinkIncidentRows(build.rows, in.Database, in.MemoryID)
	matched, hidden := crosslinkVisibleRows(ctx, matched)
	page := crosslinkPage(matched, in.Offset, limit)
	wire := make([]seam.PalaceCrosslinkRow, 0, len(page))
	for _, row := range page {
		wire = append(wire, s.crosslinkRowWire(row,
			crosslinkFollowEndpoint(build, builtScope, row.SourceDB, row.SourceID),
			crosslinkFollowEndpoint(build, builtScope, row.TargetDB, row.TargetID)))
	}
	s.readDiagnostic("crosslink_follow", in.Database, in.MemoryID, builtScope, build.revision, len(matched), hidden, started, nil)
	return seam.PalaceCrosslinkFollowPage{
		Database: in.Database, MemoryID: in.MemoryID, Scope: builtScope,
		CrosslinkRevision: build.revision, Generations: crosslinkGenerationsWire(generations),
		Freshness: string(FreshnessStamped), Rows: wire, Total: len(matched),
		Offset: in.Offset, Limit: limit,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), UntrustedData: true,
	}, nil
}

// crosslinkFollowScope validates the explicit ViewSet scope. It is sorted so two
// identical requests written in different orders reuse one built set rather than
// thrashing the projection, and the queried database must appear in it: this
// function never adds a name the caller did not write.
func crosslinkFollowScope(in seam.PalaceCrosslinkFollow) ([]string, error) {
	if !crosslinkQueryNameOK(in.Database) || in.MemoryID < 1 {
		return nil, crosslinkRefused("The Palace crosslink follow query is invalid.", "crosslink_query_invalid")
	}
	if len(in.Databases) == 0 {
		return nil, crosslinkRefused("A Palace crosslink follow must name at least one database.", "crosslink_scope_empty")
	}
	if len(in.Databases) > ProjectionMaxViewSetDatabases {
		return nil, crosslinkRefused("The Palace crosslink follow names too many databases.", "crosslink_scope_bound_exceeded")
	}
	seen := make(map[string]struct{}, len(in.Databases))
	names := make([]string, 0, len(in.Databases))
	for _, name := range in.Databases {
		if !crosslinkQueryNameOK(name) {
			return nil, crosslinkRefused("A Palace crosslink follow names an invalid database.", "crosslink_scope_invalid")
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, crosslinkRefused("A Palace crosslink follow names one database twice.", "crosslink_scope_duplicate")
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if _, ok := seen[in.Database]; !ok {
		return nil, crosslinkRefused("A Palace crosslink follow must name the database it queries.",
			"crosslink_scope_missing_database")
	}
	sort.Strings(names)
	return names, nil
}

// crosslinkFollowEndpoint renders one endpoint from the built facts. Three
// distinct answers, never collapsed: out of scope (the caller did not name this
// database, so nothing was read), resolved and present (a bounded summary at the
// built Generation), resolved and missing (the database was read and the memory is
// not in it — a dangling crosslink, presented with no invented content).
func crosslinkFollowEndpoint(build crosslinkFollowBuild, scope []string, database string, id int64) seam.PalaceCrosslinkEndpoint {
	out := crosslinkUnresolvedEndpoint(database, id)
	if !crosslinkScopeContains(scope, database) {
		out.OutOfScope = true
		return out
	}
	fact, ok := build.endpoints[crosslinkEndpointKey{database: database, id: id}]
	if !ok {
		// In scope but no fact was recorded: the build did not resolve this
		// endpoint. Reporting it unresolved is the honest answer; inventing
		// "missing" would assert a read that did not happen.
		return out
	}
	out.Resolved = true
	if fact.missing {
		out.Missing = true
		return out
	}
	out.Subject, out.UpdatedAt, out.Archived = fact.subject, fact.updatedAt, fact.archived
	return out
}

func crosslinkScopeContains(scope []string, database string) bool {
	for _, name := range scope {
		if name == database {
			return true
		}
	}
	return false
}

// crosslinkGenerationsWire renders the built Generation set onto the wire as
// {database, sequence, digest} — never a Generation value itself, which stays
// Palace-internal (ruling 8).
func crosslinkGenerationsWire(generations []Generation) []seam.PalaceCrosslinkGeneration {
	out := make([]seam.PalaceCrosslinkGeneration, 0, len(generations))
	for _, generation := range generations {
		out = append(out, seam.PalaceCrosslinkGeneration{Database: generation.Database,
			Sequence: generation.Sequence, Digest: generation.Digest})
	}
	return out
}
