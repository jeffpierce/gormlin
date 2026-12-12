package bridge

func (r *Router) routeForBrowser(schema string) routeHandler {
	switch schema {
	case SchemaStageRect:
		return r.routeStageRect
	case SchemaBrowserSecureText:
		return r.routeSecureText
	case SchemaWindowControl:
		return r.routeWindowControl
	case SchemaShellZoom:
		return r.routeShellZoom
	case SchemaBrowserControl:
		return r.routeBrowserControl
	case SchemaBrowserExtensions:
		return r.routeBrowserExtensions
	case SchemaClipboardResult:
		return r.routeClipboardResult
	}
	return nil
}
