package standingagent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// QueryRunner is the read half of a ledger transaction.
type QueryRunner interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

// LegacyDefinition is one agent as the retired ledger tables last defined it.
// It exists only for the one-time move into Palace entries (Jeff, 2026-10-27:
// an agent is a soul entry, a role entry and an agent_instructions entry).
type LegacyDefinition struct {
	StandingAgentID string
	DisplayName     string
	Enabled         bool
	Instructions    string
	// PersonaMemory and RoleMemory are the Palace memories the old persona and
	// role references named ({database, memory_id}); zero when absent.
	PersonaDatabase string
	PersonaMemory   int64
	RoleDatabase    string
	RoleMemory      int64
	// ElectedDatabase/ElectedMemory name a Palace agent_def the old election
	// pointed at; zero when the definition was ledger-authored.
	ElectedDatabase string
	ElectedMemory   int64
}

// ReadLegacyDefinitions returns each agent's newest ledger definition. A
// profile that never had the tables returns none.
func ReadLegacyDefinitions(ctx context.Context, q QueryRunner) ([]LegacyDefinition, error) {
	rows, err := q.Query(ctx, `SELECT d.standing_agent_id, d.display_name, d.enabled, d.instructions, d.persona_ref_json, d.role_ref_json, d.definition_revision
FROM standing_agent_definitions d
WHERE d.definition_revision = (SELECT max(x.definition_revision) FROM standing_agent_definitions x WHERE x.standing_agent_id = d.standing_agent_id)
ORDER BY d.standing_agent_id`)
	if err != nil {
		if isMissingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	type row struct {
		def      LegacyDefinition
		revision int64
	}
	var found []row
	for rows.Next() {
		var r row
		var enabled int64
		var persona, role string
		if err := rows.Scan(&r.def.StandingAgentID, &r.def.DisplayName, &enabled, &r.def.Instructions, &persona, &role, &r.revision); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.def.Enabled = enabled == 1
		r.def.PersonaDatabase, r.def.PersonaMemory = legacyRef(persona)
		r.def.RoleDatabase, r.def.RoleMemory = legacyRef(role)
		found = append(found, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := make([]LegacyDefinition, 0, len(found))
	for _, r := range found {
		err := q.QueryRow(ctx, `SELECT database, memory_id FROM standing_agent_definition_sources WHERE standing_agent_id=? AND definition_revision=?`,
			r.def.StandingAgentID, r.revision).Scan(&r.def.ElectedDatabase, &r.def.ElectedMemory)
		if err != nil && !errors.Is(err, sql.ErrNoRows) && !isMissingTable(err) {
			return nil, err
		}
		out = append(out, r.def)
	}
	return out, nil
}

func legacyRef(raw string) (string, int64) {
	var ref struct {
		Database string `json:"database"`
		MemoryID int64  `json:"memory_id"`
	}
	if raw == "" || json.Unmarshal([]byte(raw), &ref) != nil {
		return "", 0
	}
	return ref.Database, ref.MemoryID
}

func isMissingTable(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "no such column"))
}
