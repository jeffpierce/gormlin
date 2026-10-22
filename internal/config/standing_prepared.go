package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedStandingAgent pins one exact configuration reference and, for a
// Palace election, its verified body. It is prepared before any ledger writer
// is acquired. Callers verify it in their admission writer before use.
type PreparedStandingAgent struct {
	authority *Authority
	revision  uint64
	id        seam.OpaqueID
	source    *seam.StandingAgentElectedSource
	value     *seam.StandingAgentDefinition
}

func (a *Authority) PrepareStandingAgent(ctx context.Context, revision uint64, id seam.OpaqueID) (*PreparedStandingAgent, error) {
	if a == nil || a.ledger == nil {
		return nil, agentUnavailable("authority_unavailable")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	definition, source, err := resolveStandingAgentReference(ctx, tx, revision, id)
	closeErr := tx.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if source != nil {
		definition, err = a.resolveElected(ctx, *source)
		if err != nil {
			return nil, err
		}
	}
	return &PreparedStandingAgent{authority: a, revision: revision, id: id, source: source, value: cloneStandingDefinition(definition)}, nil
}

// VerifyPreparedStandingAgentTx checks the immutable config reference and
// source row inside the caller's writer, with no Palace I/O under that writer.
// The caller retains responsibility for checking whether the active config
// revision still permits this operation.
func (a *Authority) VerifyPreparedStandingAgentTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	if a == nil || a.ledger == nil || tx == nil || !tx.BelongsTo(a.ledger) || p == nil || p.authority != a {
		return nil, agentUnavailable("prepared_definition_owner_invalid")
	}
	definition, source, err := resolveStandingAgentReference(ctx, tx, p.revision, p.id)
	if err != nil {
		return nil, err
	}
	if source == nil && p.source == nil {
		if (definition == nil) != (p.value == nil) {
			return nil, agentUnavailable("prepared_definition_changed")
		}
		if definition != nil && (definition.Revision != p.value.Revision || definition.Digest != p.value.Digest) {
			return nil, agentUnavailable("prepared_definition_changed")
		}
		return cloneStandingDefinition(p.value), nil
	}
	if source == nil || p.source == nil || *source != *p.source {
		return nil, agentUnavailable("prepared_source_changed")
	}
	return cloneStandingDefinition(p.value), nil
}

func cloneStandingDefinition(value *seam.StandingAgentDefinition) *seam.StandingAgentDefinition {
	return seam.CloneStandingAgentDefinition(value)
}
