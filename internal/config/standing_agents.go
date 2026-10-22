package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

func bindingSet(c Config) map[seam.OpaqueID]struct{} {
	out := make(map[seam.OpaqueID]struct{}, len(c.Bindings))
	for _, binding := range c.Bindings {
		out[binding.Coordinate.ModelBindingID] = struct{}{}
	}
	return out
}

// ResolveStandingAgent resolves the exact configuration revision. A nil
// definition means the durable identity exists but has no configured reference.
func (a *Authority) ResolveStandingAgent(ctx context.Context, revision seam.ConfigRevision, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	number, err := configRevisionNumber(revision)
	if err != nil {
		return nil, agentUnavailable("config_revision_invalid")
	}
	if a == nil {
		return nil, agentUnavailable("authority_unavailable")
	}
	if a.ledger == nil {
		if id == "" {
			return nil, agentUnavailable("identity_missing")
		}
		snapshot := a.Current()
		if _, configured := snapshot.Config.StandingAgentRevisions[string(id)]; configured {
			return nil, agentUnavailable("definition_store_unavailable")
		}
		if id == seam.StandingAgentID {
			return nil, nil
		}
		return nil, agentUnavailable("identity_unknown")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	definition, source, err := resolveStandingAgentReference(ctx, tx, number, id)
	closeErr := tx.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if source == nil {
		return definition, nil
	}
	return a.resolveElected(ctx, *source)
}

// ResolveStandingAgentTx shares the caller's exact writer snapshot with a
// conversation or child admission writer. It never falls back to latest.
func ResolveStandingAgentTx(ctx context.Context, tx *ledger.WriteTx, revision uint64, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	if tx == nil {
		return nil, agentUnavailable("writer_missing")
	}
	return resolveStandingAgentTx(ctx, tx, revision, id)
}

func resolveStandingAgentTx(ctx context.Context, q standingagent.QueryRowReader, revision uint64, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	definition, source, err := resolveStandingAgentReference(ctx, q, revision, id)
	if err != nil {
		return nil, err
	}
	if source != nil {
		return nil, agentUnavailable("palace_resolution_requires_ledger_release")
	}
	return definition, nil
}

func resolveStandingAgentReference(ctx context.Context, q standingagent.QueryRowReader, revision uint64, id seam.OpaqueID) (*seam.StandingAgentDefinition, *seam.StandingAgentElectedSource, error) {
	if revision == 0 || id == "" {
		return nil, nil, agentUnavailable("identity_lookup_invalid")
	}
	snapshot, err := readRevision(ctx, q, revision)
	if err != nil {
		return nil, nil, err
	}
	ref, configured := snapshot.Config.StandingAgentRevisions[string(id)]
	if configured {
		source, err := electedSourceIfPresent(ctx, q, id, ref)
		if err != nil {
			return nil, nil, err
		}
		if source != nil {
			if source.ConfigRevision > revision {
				return nil, nil, agentUnavailable("definition_source_from_future")
			}
			return nil, source, nil
		}
		definition, err := standingagent.ReadDefinition(ctx, q, id, ref)
		if err != nil {
			return nil, nil, err
		}
		if err := standingagent.ValidateDefinition(*definition, bindingSet(snapshot.Config)); err != nil {
			return nil, nil, agentUnavailable("definition_binding_invalid")
		}
		return definition, nil, nil
	}
	var count int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM standing_agents WHERE standing_agent_id=?`, string(id)).Scan(&count); err != nil {
		return nil, nil, err
	}
	if count == 0 {
		return nil, nil, agentUnavailable("identity_unknown")
	}
	return nil, nil, nil
}

func electedSourceIfPresent(ctx context.Context, q standingagent.QueryRowReader, id seam.OpaqueID, revision uint64) (*seam.StandingAgentElectedSource, error) {
	var marker int
	err := q.QueryRow(ctx, `SELECT 1 FROM standing_agent_definition_sources WHERE standing_agent_id=? AND definition_revision=?`, string(id), revision).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return standingagent.ReadSource(ctx, q, id, revision)
}

func (a *Authority) resolveElected(ctx context.Context, source seam.StandingAgentElectedSource) (*seam.StandingAgentDefinition, error) {
	a.mu.RLock()
	resolver := a.standingResolver
	a.mu.RUnlock()
	if resolver == nil {
		return nil, agentUnavailable("palace_resolver_unavailable")
	}
	body, err := resolver.ResolveStandingAgentCapture(ctx, source)
	if err != nil {
		return nil, err
	}
	digest, err := standingagent.PalaceDefinitionDigest(source.StandingAgentID, source.Revision, body)
	if err != nil || digest != source.DefinitionDigest {
		return nil, agentUnavailable("captured_definition_digest_mismatch")
	}
	definition := &seam.StandingAgentDefinition{StandingAgentID: source.StandingAgentID, Revision: source.Revision,
		DisplayName: *body.Name, Enabled: *body.Enabled, Standing: *body.Standing,
		Digest: source.DefinitionDigest, Persona: seam.ClonePalaceInstructionRef(body.Persona),
		Role: seam.ClonePalaceInstructionRef(body.Role), Model: body.Model, Source: &source,
		Database: body.Database, Fallbacks: body.Fallbacks, MaxTokens: body.MaxTokens, ContextWindow: body.ContextWindow,
		Temperature: body.Temperature, Thinking: body.Thinking, ThinkingLevel: body.ThinkingLevel, Effort: body.Effort}
	if body.Instructions != nil {
		definition.Instructions = *body.Instructions
	}
	return seam.CloneStandingAgentDefinition(definition), nil
}

func (a *Authority) ResolveStandingAgentBinding(ctx context.Context, revision seam.ConfigRevision, bindingID seam.OpaqueID) (seam.BindingCoordinate, error) {
	number, err := configRevisionNumber(revision)
	if err != nil {
		return seam.BindingCoordinate{}, agentUnavailable("config_revision_invalid")
	}
	if a == nil || a.ledger == nil {
		if a == nil {
			return seam.BindingCoordinate{}, agentUnavailable("binding_unavailable")
		}
		snapshot := a.Current()
		if snapshot.Revision != number {
			return seam.BindingCoordinate{}, agentUnavailable("config_revision_unavailable")
		}
		for _, binding := range snapshot.Config.Bindings {
			if binding.Coordinate.ModelBindingID == bindingID {
				return binding.Coordinate, nil
			}
		}
		return seam.BindingCoordinate{}, agentUnavailable("binding_unknown")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return seam.BindingCoordinate{}, err
	}
	defer tx.Close()
	snapshot, err := readRevision(ctx, tx, number)
	if err != nil {
		return seam.BindingCoordinate{}, err
	}
	var found *seam.BindingCoordinate
	for _, binding := range snapshot.Config.Bindings {
		if binding.Coordinate.ModelBindingID != bindingID {
			continue
		}
		if found != nil {
			return seam.BindingCoordinate{}, agentUnavailable("binding_ambiguous")
		}
		value := binding.Coordinate
		found = &value
	}
	if found == nil {
		return seam.BindingCoordinate{}, agentUnavailable("binding_unknown")
	}
	return *found, nil
}

func configRevisionNumber(revision seam.ConfigRevision) (uint64, error) {
	if revision.IsZero() {
		return 0, fmt.Errorf("missing config revision")
	}
	raw, err := json.Marshal(revision)
	if err != nil || len(raw) == 0 || raw[0] == '"' || string(raw) == "null" {
		return 0, fmt.Errorf("config revision must be canonical numeric")
	}
	return strconv.ParseUint(string(raw), 10, 64)
}

func validateStandingDefinitionsTx(ctx context.Context, tx *ledger.WriteTx, c Config) error {
	for id, revision := range c.StandingAgentRevisions {
		source, err := electedSourceIfPresent(ctx, tx, seam.OpaqueID(id), revision)
		if err != nil {
			return configError(seam.CodeConfigInvalid, "standing_agent_source_invalid", "A configured standing-agent source is invalid.")
		}
		if source == nil {
			definition, err := standingagent.ReadDefinition(ctx, tx, seam.OpaqueID(id), revision)
			if err != nil || standingagent.ValidateDefinition(*definition, bindingSet(c)) != nil {
				return configError(seam.CodeConfigInvalid, "standing_agent_definition_invalid", "A configured standing-agent definition is invalid.")
			}
		}
	}
	return nil
}

func agentUnavailable(cause string) error {
	return seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, Message: "The standing-agent definition is unavailable.", UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: cause}}
}

var _ seam.StandingAgentResolver = (*Authority)(nil)
