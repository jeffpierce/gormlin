// Package hostmigrations is retired: the ledger and its migrations are gone
// (docs/storage-four-homes-2026-10-27.md). RegisterAll stays only so callers
// compile until wave C deletes this package.
package hostmigrations

// RegisterAll registers nothing; no state lives in a ledger any more.
func RegisterAll() {}
