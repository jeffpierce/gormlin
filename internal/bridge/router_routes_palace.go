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
	case SchemaPalaceIndexStart, SchemaPalaceIndexStatus, SchemaPalaceIndexControl:
		return r.routePalaceIndex
	case SchemaPalaceGraphQuery:
		return r.routePalaceGraph
	case SchemaPalaceGraphMutate:
		return r.routePalaceGraphMutation
	}
	return nil
}
