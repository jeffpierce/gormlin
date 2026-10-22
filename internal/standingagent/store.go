package standingagent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type QueryRowReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}
type Repository struct{ ledger *ledger.Ledger }

func NewRepository(l *ledger.Ledger) *Repository { return &Repository{ledger: l} }

func (r *Repository) WriteDefinitionTx(ctx context.Context, tx *ledger.WriteTx, definition seam.StandingAgentDefinition, configRevision uint64) error {
	return WriteDefinitionTx(ctx, tx, definition, configRevision)
}

func WriteDefinitionTx(ctx context.Context, tx *ledger.WriteTx, definition seam.StandingAgentDefinition, configRevision uint64) error {
	if tx == nil || configRevision == 0 {
		return unavailable("definition_writer_unavailable")
	}
	if err := ValidateDefinition(definition, nil); err != nil || definition.Digest != DefinitionDigest(definition) {
		return unavailable("definition_invalid")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(ctx, `INSERT OR IGNORE INTO standing_agents(standing_agent_id,created_at) VALUES(?,?)`, string(definition.StandingAgentID), now); err != nil {
		return err
	}
	persona, err := instructionRefJSON(definition.Persona)
	if err != nil {
		return unavailable("definition_invalid")
	}
	role, err := instructionRefJSON(definition.Role)
	if err != nil {
		return unavailable("definition_invalid")
	}
	_, err = tx.Exec(ctx, `INSERT INTO standing_agent_definitions(standing_agent_id,definition_revision,display_name,enabled,instructions,default_model_binding_id,digest,config_revision,created_at,persona_ref_json,role_ref_json) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(definition.StandingAgentID), int64(definition.Revision), definition.DisplayName, definition.Enabled, definition.Instructions, string(definition.DefaultModelBindingID), definition.Digest, int64(configRevision), now, persona, role)
	return err
}

func (r *Repository) ReadDefinition(ctx context.Context, q QueryRowReader, id seam.OpaqueID, revision uint64) (*seam.StandingAgentDefinition, error) {
	return ReadDefinition(ctx, q, id, revision)
}

func ReadDefinition(ctx context.Context, q QueryRowReader, id seam.OpaqueID, revision uint64) (*seam.StandingAgentDefinition, error) {
	if q == nil || id == "" || revision == 0 {
		return nil, unavailable("definition_lookup_invalid")
	}
	var storedID, displayName, instructions, bindingID, digest, createdAt, personaJSON, roleJSON string
	var storedRevision, enabled, configRevision int64
	err := q.QueryRow(ctx, `SELECT standing_agent_id,definition_revision,display_name,enabled,instructions,default_model_binding_id,digest,config_revision,created_at,persona_ref_json,role_ref_json FROM standing_agent_definitions WHERE standing_agent_id=? AND definition_revision=?`, string(id), int64(revision)).Scan(&storedID, &storedRevision, &displayName, &enabled, &instructions, &bindingID, &digest, &configRevision, &createdAt, &personaJSON, &roleJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, unavailable("definition_not_found")
	}
	if err != nil {
		return nil, err
	}
	if storedRevision <= 0 || configRevision <= 0 || storedID != string(id) || uint64(storedRevision) != revision || (enabled != 0 && enabled != 1) || createdAt == "" {
		return nil, unavailable("definition_corrupt")
	}
	persona, err := decodeInstructionRef(personaJSON)
	if err != nil {
		return nil, unavailable("definition_corrupt")
	}
	role, err := decodeInstructionRef(roleJSON)
	if err != nil {
		return nil, unavailable("definition_corrupt")
	}
	definition := &seam.StandingAgentDefinition{StandingAgentID: seam.OpaqueID(storedID), Revision: uint64(storedRevision), DisplayName: displayName, Enabled: enabled == 1, Instructions: instructions, DefaultModelBindingID: seam.OpaqueID(bindingID), Digest: digest, Persona: persona, Role: role}
	if err := ValidateDefinition(*definition, nil); err != nil || digest != DefinitionDigest(*definition) {
		return nil, unavailable("definition_corrupt")
	}
	return definition, nil
}

func instructionRefJSON(ref *seam.PalaceInstructionRef) (string, error) {
	if ref == nil {
		return "", nil
	}
	raw, err := json.Marshal(ref)
	return string(raw), err
}

func decodeInstructionRef(raw string) (*seam.PalaceInstructionRef, error) {
	if raw == "" {
		return nil, nil
	}
	var ref seam.PalaceInstructionRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil {
		return nil, err
	}
	return &ref, nil
}

func (r *Repository) ReadDefinitions(ctx context.Context, q QueryRowReader, refs map[string]uint64, bindings map[seam.OpaqueID]struct{}) ([]seam.StandingAgentDefinition, error) {
	return ReadDefinitions(ctx, q, refs, bindings)
}

func ReadDefinitions(ctx context.Context, q QueryRowReader, refs map[string]uint64, bindings map[seam.OpaqueID]struct{}) ([]seam.StandingAgentDefinition, error) {
	if err := ValidateReferences(refs); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(refs))
	for id := range refs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]seam.StandingAgentDefinition, 0, len(ids))
	for _, id := range ids {
		definition, err := ReadDefinition(ctx, q, seam.OpaqueID(id), refs[id])
		if err != nil {
			return nil, err
		}
		if err := ValidateDefinition(*definition, bindings); err != nil {
			return nil, unavailable("definition_binding_invalid")
		}
		out = append(out, *definition)
	}
	if out == nil {
		out = []seam.StandingAgentDefinition{}
	}
	return out, nil
}

func unavailable(cause string) error {
	return seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, Message: "The standing-agent definition is unavailable.", UnderlyingCause: seam.UnderlyingCause{Source: "standingagent", Type: cause}}
}
