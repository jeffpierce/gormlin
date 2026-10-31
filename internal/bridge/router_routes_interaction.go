package bridge

func (r *Router) routeForInteraction(schema string) routeHandler {
	switch schema {
	case SchemaAskUserPending, SchemaAskUserAnswer:
		return r.routeAskUser
	case SchemaPlanState, SchemaPlanDecide:
		return r.routePlan
	case SchemaLiveControlQuery, SchemaLiveControlCommand, SchemaLiveControlRead, SchemaLiveControlHistory:
		return r.routeLiveControl
	}
	return nil
}
