package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) ApplyPreparedProviderCommandTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedProviderCommand, handoff ProviderCommandHandoff) (ProviderCommandReceipt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.ledger == nil || tx == nil || !tx.BelongsTo(a.ledger) || p == nil || p.authority != a {
		return ProviderCommandReceipt{}, configError(seam.CodeConfigInvalid, "provider_command_owner", "The provider command transaction does not belong to this authority.")
	}
	fresh, found, err := lookupProviderCommandTx(ctx, tx, p.command.CommandID, p.digest)
	if err != nil {
		return ProviderCommandReceipt{}, err
	}
	if found {
		return fresh, nil
	}
	if p.replay {
		return ProviderCommandReceipt{}, configError(seam.CodePolicyUnavailable, "provider_command_replay_missing", "The previously saved provider command receipt is unavailable.")
	}
	if p.candidate == nil {
		return ProviderCommandReceipt{}, configError(seam.CodeConfigInvalid, "provider_command_candidate_missing", "The provider command candidate is missing.")
	}
	if err := validateProviderHandoff(handoff); err != nil {
		return ProviderCommandReceipt{}, err
	}
	next := p.Snapshot()
	if next.Revision != p.command.ExpectedRevision+1 || next.Config.Providers == nil {
		return ProviderCommandReceipt{}, configError(seam.CodeConfigInvalid, "provider_command_candidate_shape", "The provider command candidate is invalid.")
	}
	for _, route := range handoff.NewRoutes {
		generation, ok := next.Config.Providers.RouteGenerations[string(route.RouteInstanceID)]
		if !ok || generation != route.Generation {
			return ProviderCommandReceipt{}, configError(seam.CodeConfigConflict, "provider_command_generation", "The provider handoff generation does not match the prepared configuration.")
		}
	}
	var active int64
	if err := tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&active); err != nil {
		return ProviderCommandReceipt{}, err
	}
	if uint64(active) != p.command.ExpectedRevision {
		a.log.Warn("provider publication revision changed", "module", "config",
			"command_id", p.command.CommandID, "attempt_id", handoff.AttemptID,
			"prepared_revision", p.command.ExpectedRevision, "current_revision", active,
			"cause", "provider_command_revision_changed")
		return ProviderCommandReceipt{}, configError(seam.CodeConfigStale, "provider_command_revision_changed", "The provider configuration changed before publication.")
	}
	if err := validateEnabledRouteSet(next.Config.Providers, handoff.NewRoutes, handoff.Unavailable, p.command.CommandID); err != nil {
		return ProviderCommandReceipt{}, err
	}
	if err := validateCredentialSet(next.Config.Providers, handoff.NewRoutes, handoff.Credentials); err != nil {
		return ProviderCommandReceipt{}, err
	}
	if err := validateBindingIdentityHistoryTx(ctx, tx, next.Config); err != nil {
		return ProviderCommandReceipt{}, err
	}
	if p.candidate.control != nil {
		controlReceipt, err := a.ApplyPreparedControlSnapshotTx(ctx, tx, p.candidate.control, next)
		if err != nil {
			return ProviderCommandReceipt{}, err
		}
		if controlReceipt.Outcome != "applied" || controlReceipt.ResultingRevision == nil || *controlReceipt.ResultingRevision != next.Revision {
			return ProviderCommandReceipt{}, configError(seam.CodeConfigConflict, "joined_control_receipt", "The joined settings receipt does not match provider publication.")
		}
	} else {
		if err := insertRevisionTx(ctx, tx, next); err != nil {
			return ProviderCommandReceipt{}, err
		}
		result, err := tx.Exec(ctx, "UPDATE configuration_active SET revision=? WHERE singleton=1 AND revision=?", next.Revision, p.command.ExpectedRevision)
		if err != nil {
			return ProviderCommandReceipt{}, err
		}
		if affected, err := result.RowsAffected(); err != nil || affected != 1 {
			a.log.Warn("provider publication compare-and-swap failed", "module", "config",
				"command_id", p.command.CommandID, "attempt_id", handoff.AttemptID,
				"prepared_revision", p.command.ExpectedRevision, "proposed_revision", next.Revision,
				"cause", "provider_command_revision_race", "rows_affected", affected)
			return ProviderCommandReceipt{}, configError(seam.CodeConfigStale, "provider_command_revision_race", "The provider configuration changed before publication.")
		}
	}
	receipt := ProviderCommandReceipt{
		CommandID: p.command.CommandID, AttemptID: handoff.AttemptID, ReceiptID: seam.NewOpaqueID(),
		ReservationReceiptID: handoff.ReservationReceiptID, RequestDigest: p.digest,
		CredentialPlanDigest: p.command.CredentialPlanDigest, Source: p.command.Source,
		Endpoint: cloneEndpoint(p.command.Endpoint), ExpectedRevision: p.command.ExpectedRevision,
		PriorRevision: p.command.ExpectedRevision, ResultingRevision: next.Revision,
		PriorRoutes: append([]ProviderRouteKey(nil), handoff.PriorRoutes...),
		NewRoutes:   append([]ProviderRouteKey(nil), handoff.NewRoutes...),
		Credentials: append([]ProviderCredentialCoordinate(nil), handoff.Credentials...),
		Unavailable: append([]providerruntime.RouteUnavailable(nil), handoff.Unavailable...),
		Category:    handoff.Category, Outcome: "applied", CreatedAt: providerReceiptNow(),
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return ProviderCommandReceipt{}, configError(seam.CodeConfigInvalid, "provider_command_receipt_size", "The provider command receipt could not be encoded.")
	}
	_, err = tx.Exec(ctx, "INSERT INTO provider_command_receipts(command_id,request_digest,attempt_id,receipt_id,expected_revision,resulting_revision,outcome,receipt_json,created_at) VALUES(?,?,?,?,?,?,?,?,?)", receipt.CommandID, receipt.RequestDigest, receipt.AttemptID, receipt.ReceiptID, receipt.ExpectedRevision, receipt.ResultingRevision, receipt.Outcome, string(raw), receipt.CreatedAt.Format("2006-01-02T15:04:05.999999999Z07:00"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ProviderCommandReceipt{}, configError(seam.CodeConfigConflict, "provider_command_replay_race", "The provider command was already recorded.")
		}
		return ProviderCommandReceipt{}, err
	}
	return cloneProviderReceipt(receipt), nil
}

func validateProviderHandoff(h ProviderCommandHandoff) error {
	if !boundedCommandID(h.AttemptID) {
		return configError(seam.CodeConfigInvalid, "provider_handoff_bounds", "The provider handoff attempt identity is invalid.")
	}
	if len(h.NewRoutes)+len(h.Unavailable) > 0 && !boundedCommandID(h.ReservationReceiptID) {
		return configError(seam.CodeConfigInvalid, "provider_handoff_reservation", "A provider replacement handoff requires its reservation receipt.")
	}
	if h.Category != "provider_replacement" && h.Category != "provider_bootstrap" {
		return configError(seam.CodeConfigInvalid, "provider_handoff_category", "The provider handoff category is unsupported.")
	}
	if err := validateRouteKeys(h.PriorRoutes); err != nil {
		return err
	}
	if err := validateRouteKeys(h.NewRoutes); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(h.Credentials))
	for _, coordinate := range h.Credentials {
		key := string(coordinate.CredentialReferenceID)
		if !boundedCommandText(key, maxProviderCommandIDBytes) || !boundedCommandID(coordinate.AccountID) || !boundedCommandID(coordinate.SourceID) || coordinate.SourceRevision <= 0 || coordinate.ReferenceRevision <= 0 || coordinate.ResolverRevision <= 0 || coordinate.Generation <= 0 || !boundedCommandText(string(coordinate.EffectiveAuthClass), maxProviderCommandTextBytes) {
			return configError(seam.CodeConfigInvalid, "provider_handoff_credential", "The provider handoff credential coordinate is invalid.")
		}
		if (coordinate.PinID == "") != (coordinate.PinRevision == 0) || coordinate.PinRevision < 0 || (coordinate.PinID != "" && !boundedCommandText(coordinate.PinID, maxProviderCommandIDBytes)) {
			return configError(seam.CodeConfigInvalid, "provider_handoff_subject_pin", "The provider handoff subject pin coordinate is invalid.")
		}
		if _, exists := seen[key]; exists {
			return configError(seam.CodeConfigInvalid, "provider_handoff_credential_duplicate", "The provider handoff repeats a credential reference.")
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateRouteKeys(routes []ProviderRouteKey) error {
	seen := make(map[seam.OpaqueID]struct{}, len(routes))
	for _, route := range routes {
		if !boundedCommandID(route.RouteInstanceID) || route.Generation <= 0 {
			return configError(seam.CodeConfigInvalid, "provider_handoff_route", "The provider handoff route coordinate is invalid.")
		}
		if _, exists := seen[route.RouteInstanceID]; exists {
			return configError(seam.CodeConfigInvalid, "provider_handoff_route_duplicate", "The provider handoff repeats a route coordinate.")
		}
		seen[route.RouteInstanceID] = struct{}{}
	}
	return nil
}

func cloneEndpoint(endpoint *seam.SurfaceEndpoint) *seam.SurfaceEndpoint {
	if endpoint == nil {
		return nil
	}
	copyOfEndpoint := *endpoint
	return &copyOfEndpoint
}
