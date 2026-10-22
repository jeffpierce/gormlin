package bridge

func (r *Router) routeForBrowser(schema string) routeHandler {
	switch schema {
	case SchemaStageRect:
		return r.routeStageRect
	case SchemaWindowControl:
		return r.routeWindowControl
	case SchemaShellZoom:
		return r.routeShellZoom
	case SchemaBrowserControl:
		return r.routeBrowserControl
	}
	return nil
}
