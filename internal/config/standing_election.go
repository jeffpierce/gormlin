package config

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// The commit receipt is logged only after the durable action exists. The
// source query uses its resulting revision, so a rejected edit logs nothing.
func (a *Authority) logStandingElectionCommit(ctx context.Context, receipt seam.ConfigApplyReceipt) {
	if a == nil || a.ledger == nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil {
		return
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return
	}
	var id string
	var revision uint64
	err = tx.QueryRow(ctx, `SELECT standing_agent_id,definition_revision FROM standing_agent_definition_sources WHERE config_revision=?`, *receipt.ResultingRevision).Scan(&id, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Close()
		return
	}
	if err != nil {
		_ = tx.Close()
		return
	}
	source, err := standingagent.ReadSource(ctx, tx, seam.OpaqueID(id), revision)
	_ = tx.Close()
	if err != nil {
		return
	}
	definition, err := a.resolveElected(ctx, *source)
	if err != nil {
		a.log.Warn("standing agent election receipt could not resolve", "module", "agents", "receipt", true,
			"command_id", receipt.CommandID, "standing_agent_id", id, "config_revision", source.ConfigRevision)
		return
	}
	a.log.Info("standing agent definition elected", "module", "agents", "receipt", true,
		"command_id", receipt.CommandID, "standing_agent_id", id, "database", source.Reference.Database,
		"memory_id", source.Reference.MemoryID, "body_digest", source.BodyDigest,
		"definition_digest", source.DefinitionDigest, "definition_revision", source.Revision,
		"config_revision", source.ConfigRevision, "standing", definition.Standing, "enabled", definition.Enabled)
}

func validateElectionEdit(edit seam.StandingAgentEdit, refs map[string]uint64) (seam.Code, error) {
	if err := standingagent.ValidateID(edit.StandingAgentID); err != nil {
		return seam.CodeConfigInvalid, err
	}
	if edit.Election == nil || edit.Election.Database == "" || edit.Election.MemoryID <= 0 || edit.Election.ExpectedUpdatedAt == "" ||
		edit.DisplayName != "" || edit.Enabled || edit.Instructions != "" || edit.DefaultModelBindingID != "" || edit.PalaceSources != nil {
		return seam.CodeConfigInvalid, &standingagent.ValidationError{Reason: "election requires only Palace source coordinates"}
	}
	if err := standingagent.ValidateReferences(refs); err != nil {
		return seam.CodeConfigInvalid, err
	}
	current := refs[string(edit.StandingAgentID)]
	if current != edit.ExpectedDefinitionRevision {
		return seam.CodeGenerationStale, &standingagent.ValidationError{Reason: "definition revision is stale"}
	}
	if current >= math.MaxInt64 || current == 0 && len(refs) >= standingagent.MaxDefinitions {
		return seam.CodeConfigInvalid, &standingagent.ValidationError{Reason: "definition revision cannot advance"}
	}
	return "", nil
}

// SetStandingAgentCaptureStore installs the Palace capture port after the
// Palace Store opens. A capture always completes before a ledger writer opens.
func (a *Authority) SetStandingAgentCaptureStore(store seam.StandingAgentCaptureStore) {
	a.mu.Lock()
	a.standingCapture = store
	a.mu.Unlock()
}

// ConfigureStandingAgentPalace installs both ports from the same Palace Store.
// Resolution is invoked after closing ledger reads, including ReadConfig.
func (a *Authority) ConfigureStandingAgentPalace(capture seam.StandingAgentCaptureStore, resolver seam.StandingAgentCapturedResolver) {
	a.mu.Lock()
	a.standingCapture = capture
	a.standingResolver = resolver
	a.mu.Unlock()
}

func (a *Authority) prepareStandingElection(ctx context.Context, p *PreparedControlChange) {
	if p == nil || p.next == nil || p.command.Patch.StandingAgent == nil || p.command.Patch.StandingAgent.Election == nil {
		return
	}
	p.electionCaptureAttempted = true
	edit := p.command.Patch.StandingAgent
	a.mu.RLock()
	store := a.standingCapture
	a.mu.RUnlock()
	if store == nil {
		p.rejectElection(seam.CodeAgentUnavailable, "Palace agent definition capture is unavailable.")
		return
	}
	captured, err := store.CaptureStandingAgent(ctx, seam.StandingAgentCapture{
		StandingAgentID: edit.StandingAgentID, Database: edit.Election.Database,
		MemoryID: edit.Election.MemoryID, ExpectedUpdatedAt: edit.Election.ExpectedUpdatedAt,
	})
	if err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) {
			p.rejectElection(typed.Code, typed.Message)
		} else {
			p.rejectElection(seam.CodeAgentUnavailable, "Palace agent definition capture failed.")
		}
		return
	}
	revision := edit.ExpectedDefinitionRevision + 1
	digest, err := standingagent.PalaceDefinitionDigest(edit.StandingAgentID, revision, captured.Body)
	if err != nil || revision > math.MaxInt64 {
		p.rejectElection(seam.CodeAgentUnavailable, "Palace agent definition is invalid.")
		return
	}
	source := seam.StandingAgentElectedSource{
		StandingAgentID: edit.StandingAgentID, Revision: revision,
		ConfigRevision: p.next.Revision, Reference: captured.Reference,
		BodyDigest: captured.BodyDigest, DefinitionDigest: digest,
	}
	if standingagent.ValidateElectedSource(source) != nil {
		p.rejectElection(seam.CodeAgentUnavailable, "Palace agent definition reference is invalid.")
		return
	}
	p.electedSource = &source
}

func (p *PreparedControlChange) rejectElection(code seam.Code, message string) {
	p.next = nil
	p.receipt.Outcome = "rejected"
	p.receipt.ErrorCode = code
	p.receipt.Message = message
	p.receipt.ResultingRevision = nil
}
