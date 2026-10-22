package bridge

// Preserve the existing wire spellings and seam-owned aliases.
const (
	SchemaHostReady   = "gormlin.host.ready.v1"
	SchemaBridgeError = "gormlin.bridge.error.v1"
)

func registerHostSchemas(table map[Kind]map[string]struct{}) {
	table[KindEvent][SchemaHostReady] = struct{}{}
	table[KindReply][SchemaBridgeError] = struct{}{}
}
