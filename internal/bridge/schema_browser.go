package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// Preserve the existing wire spellings and seam-owned aliases.
const (
	SchemaStageRect      = "gormlin.stage.rect.v1"
	SchemaBrowserState   = "gormlin.browser.state.v1"
	SchemaWindowControl  = "gormlin.window.control.v1"
	SchemaShellZoom      = seam.SchemaShellZoom
	SchemaBrowserControl = "gormlin.browser.control.v1"
)

func registerBrowserSchemas(table map[Kind]map[string]struct{}) {
	table[KindCommand][SchemaWindowControl] = struct{}{}
	table[KindCommand][SchemaShellZoom] = struct{}{}
	table[KindCommand][SchemaBrowserControl] = struct{}{}
	registerBrowserExtensionSchemas(table)
	table[KindEvent][SchemaStageRect] = struct{}{}
	table[KindReply][SchemaWindowControl] = struct{}{}
	table[KindReply][SchemaShellZoom] = struct{}{}
	table[KindReply][SchemaBrowserControl] = struct{}{}
}
