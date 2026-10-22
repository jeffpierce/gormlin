package bridge

func (r *Router) routeForPalace(schema string) routeHandler {
	switch schema {
	case SchemaPalaceDatabases, SchemaPalaceRecent, SchemaPalaceSet:
		return r.routePalace
	case SchemaPalaceDatabaseCreate:
		return r.routePalaceDatabaseCreate
	case SchemaPalaceInstructionCapture, SchemaPalaceInstructionResolve:
		return r.routePalaceInstructions
	case SchemaPalaceMemoryQuery, SchemaPalaceMemoryGet, SchemaPalaceMemoryMutate:
		return r.routePalaceMemory
	case SchemaPalaceSemanticEmbed, SchemaPalaceSemanticSearch:
		return r.routePalaceSemantic
	case SchemaPalaceRecallQuery:
		return r.routePalaceRecall
	case SchemaPalaceIndexStart, SchemaPalaceIndexStatus, SchemaPalaceIndexControl:
		return r.routePalaceIndex
	// Coverage is a query and never a command (palace-index-coverage.v1.md's Wire
	// shape), so it is its own route with its own service and its own refusal.
	case SchemaPalaceIndexCoverage:
		return r.routePalaceIndexCoverage
	case SchemaPalaceMaintenanceAudit, SchemaPalaceMaintenanceRepair:
		return r.routePalaceMaintenance
	case SchemaPalaceGraphQuery:
		return r.routePalaceGraph
	case SchemaPalaceGraphMutate:
		return r.routePalaceGraphMutation
	// The two read-only graph verbs ruling 23 adds (route_palace_graph_context.go).
	// They share one service with each other and none with the two above, so they
	// are their own routes and refuse independently of graph query/mutation.
	case SchemaPalaceGraphContext:
		return r.routePalaceGraphContext
	case SchemaPalaceGraphExpand:
		return r.routePalaceGraphExpand
	// Crosslink: the two reads share one route and one reader; the mutation is its
	// own route on the command lane against the one writer of crosslink bytes
	// (route_palace_crosslink.go).
	case SchemaPalaceCrosslinkQuery, SchemaPalaceCrosslinkFollow:
		return r.routePalaceCrosslinkRead
	case SchemaPalaceCrosslinkMutate:
		return r.routePalaceCrosslinkMutate
	// Similarity: both verbs are queries and neither is a command — the projection
	// "writes nothing: no edge, no memory field, no receipt, no file, no access
	// counter" (palace-similarity.v1.md) — so they share one route, one reader and
	// the diagnostic lane (route_palace_similarity.go).
	case SchemaPalaceSimilarityNeighbors, SchemaPalaceSimilarityStats:
		return r.routePalaceSimilarity
	// Backup: the mutation is the contract's one COMMAND and rides the command lane
	// against the Store, which is the single writer of every artifact and receipt;
	// list and verify write nothing to either path and share the read route
	// (route_palace_backup.go).
	case SchemaPalaceBackupMutate:
		return r.routePalaceBackupMutate
	case SchemaPalaceBackupList, SchemaPalaceBackupVerify:
		return r.routePalaceBackupRead
	// Citations: ONE query carrying all four actions (forward, backlinks, stats,
	// drift), because the contract names one schema and puts the action in the
	// payload, and because they are one service method over one built projection.
	// `drift` is a read too — it reports a diff with `applied` always false — so
	// nothing here rides the command lane (route_palace_citations.go).
	case SchemaPalaceCitationsQuery:
		return r.routePalaceCitations
	// Scoped bootstrap: one query, one action, one service method. It writes
	// nothing — "no command_id, no CAS fence, no durable receipt" — so it is a query
	// and never a command (route_palace_bootstrap.go).
	case SchemaPalaceBootstrap:
		return r.routePalaceBootstrap
	}
	return nil
}
