package bridge

// schemaTable is initialized before the existing domain init registrations.
var schemaTable = newSchemaTable()

func newSchemaTable() map[Kind]map[string]struct{} {
	table := map[Kind]map[string]struct{}{
		KindCommand: {}, KindEvent: {}, KindQuery: {}, KindReply: {},
	}
	registerMessageSchemas(table)
	registerRecoverySchemas(table)
	registerBrowserSchemas(table)
	registerHostSchemas(table)
	registerDiagnosticSchemas(table)
	return table
}

// KnownSchema checks registration for this exact kind, including query/reply pairs.
func KnownSchema(kind Kind, schema string) bool {
	schemas, ok := schemaTable[kind]
	if !ok {
		return false
	}
	_, ok = schemas[schema]
	return ok
}
