package bridge

func (r *Router) routeForPalace(schema string) routeHandler {
	switch schema {
	case SchemaPalaceDatabases, SchemaPalaceRecent, SchemaPalaceSet:
		return r.routePalace
	case SchemaPalaceDatabaseCreate:
		return r.routePalaceDatabaseCreate
	case SchemaPalaceMemoryQuery, SchemaPalaceMemoryGet, SchemaPalaceMemoryMutate:
		return r.routePalaceMemory
	case SchemaPalaceSemanticEmbed, SchemaPalaceSemanticSearch:
		return r.routePalaceSemantic
	case SchemaPalaceRecallQuery:
		return r.routePalaceRecall
	case SchemaPalaceBootstrap:
		return r.routePalaceBootstrap
	case SchemaPalaceCitationsQuery:
		return r.routePalaceCitations
	case SchemaPalaceSimilarityNeighbors, SchemaPalaceSimilarityStats, SchemaPalaceSimilarityTask:
		return r.routePalaceSimilarity
	case SchemaPalaceIndexStart, SchemaPalaceIndexStatus, SchemaPalaceIndexControl:
		return r.routePalaceIndex
	case SchemaPalaceIndexRecovery, SchemaPalaceIndexReplayRecorded:
		return r.routePalaceIndexRecovery
	case SchemaPalaceGraphQuery:
		return r.routePalaceGraph
	case SchemaPalaceGraphMutate:
		return r.routePalaceGraphMutation
	}
	return nil
}
