package standingagent

import (
	"context"
	"database/sql"
)

// QueryRunner is kept so the boot call compiles until wave C removes it.
type QueryRunner interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

// LegacyDefinition is kept for the boot call's type until wave C removes it.
type LegacyDefinition struct {
	StandingAgentID string
	DisplayName     string
	Enabled         bool
	Instructions    string
	PersonaDatabase string
	PersonaMemory   int64
	RoleDatabase    string
	RoleMemory      int64
	ElectedDatabase string
	ElectedMemory   int64
}

// ReadLegacyDefinitions returns nothing: the ledger tables that held agent
// definitions are deleted and nothing is carried over from them. An agent is
// defined by its Palace entries.
func ReadLegacyDefinitions(_ context.Context, _ QueryRunner) ([]LegacyDefinition, error) {
	return nil, nil
}
