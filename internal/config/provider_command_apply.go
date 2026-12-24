package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ApplyPreparedProviderCommand saves and publishes the prepared provider
// configuration and returns the receipt for the caller's runtime handoff. The
// receipt is built for the caller and is not stored. The change is live when this returns, so
// all supplied settings sections are saved in the same atomic replacement.
func (a *Authority) ApplyPreparedProviderCommand(ctx context.Context, p *PreparedProviderCommand, handoff ProviderCommandHandoff, joined ...map[string]any) (ProviderCommandReceipt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.homes == nil || p == nil || p.authority != a {
		return ProviderCommandReceipt{}, configError(seam.CodeConfigInvalid, "provider_command_missing", "The provider command or configuration is missing.")
	}
	if p.candidate == nil {
		return ProviderCommandReceipt{}, configError(seam.CodeConfigInvalid, "provider_command_candidate_missing", "The provider command candidate is missing.")
	}
	if err := validateProviderHandoff(handoff); err != nil {
		return ProviderCommandReceipt{}, err
	}
	next := &p.candidate.next
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	// The candidate (and the runtime candidate prepared beside it) is bound to
	// the revision it was built on. Every settings writer holds the activation
	// gate once provider control is installed, so live has moved only if a
	// writer ran before that (startup). Publishing over it would drop that
	// write; the coordinator instead re-applies the command's delta to the live
	// settings (provideractivation provider_delta.go). Nothing is refused to a person.
	base := p.candidate.expected
	if live := a.Current().Revision; live != base {
		a.log.Info("provider publication deferred: settings moved since preparation", "module", "config",
			"command_id", p.command.CommandID, "attempt_id", handoff.AttemptID,
			"base_revision", base, "live_revision", live, "cause", ProviderBaseMovedCause,
			"effect", "the delta is re-applied to the live settings")
		return ProviderCommandReceipt{}, configError(seam.CodeConfigConflict, ProviderBaseMovedCause, "Settings changed while this provider change was being saved; it is applied again to the current settings.")
	}
	if live, err := a.activeSnapshot(); err == nil {
		p.prior = live // the exact snapshot this publication replaces, for reconciliation
	}
	receipt := ProviderCommandReceipt{
		CommandID: p.command.CommandID, AttemptID: handoff.AttemptID, ReceiptID: seam.NewOpaqueID(),
		ReservationReceiptID: handoff.ReservationReceiptID,
		Source:               p.command.Source,
		Endpoint:             cloneEndpoint(p.command.Endpoint), ExpectedRevision: p.command.ExpectedRevision,
		PriorRevision: base, ResultingRevision: next.Revision,
		PriorRoutes: append([]ProviderRouteKey(nil), handoff.PriorRoutes...),
		NewRoutes:   append([]ProviderRouteKey(nil), handoff.NewRoutes...),
		Credentials: append([]ProviderCredentialCoordinate(nil), handoff.Credentials...),
		Unavailable: append([]providerruntime.RouteUnavailable(nil), handoff.Unavailable...),
		Category:    handoff.Category, Outcome: "applied", CreatedAt: providerReceiptNow(),
	}
	if _, err := providerReceiptJSON(receipt); err != nil {
		return ProviderCommandReceipt{}, err
	}
	p.receipt = cloneProviderReceipt(receipt)
	if p.candidate.control != nil {
		_, err := a.applyPreparedControlLocked(ctx, p.candidate.control, next, joined...)
		if err != nil {
			return ProviderCommandReceipt{}, err
		}
	} else {
		// The revision matches, but a followed link stores its folder without a
		// new one. It goes into the candidate, which ObservePreparedProviderCommand
		// compares with what is saved.
		live, _ := a.Security()
		next.Config.Security.Permissions = keepFollowedFolders(next.Config.Security.Permissions, live.Permissions)
		if err := a.publishLocked(cloneSnapshot(*next), "", joined...); err != nil {
			return ProviderCommandReceipt{}, err
		}
	}
	return cloneProviderReceipt(receipt), nil
}

func validateProviderHandoff(h ProviderCommandHandoff) error {
	if !boundedCommandID(h.AttemptID) {
		return configError(seam.CodeConfigInvalid, "provider_handoff_bounds", "The provider handoff attempt identity is invalid.")
	}
	// A handoff carries a reservation receipt only when a route needed a new
	// generation. Since caafd6f8 a command that changes no route reuses every
	// generation and reserves nothing, and requiring a receipt whenever routes
	// were listed refused every such command: the project lead could not switch image
	// generation on for an account (ERR-CONFIG-INVALID, 2026-11-10). A receipt
	// that is present must still be a well-formed identity.
	if h.ReservationReceiptID != "" && !boundedCommandID(h.ReservationReceiptID) {
		return configError(seam.CodeConfigInvalid, "provider_handoff_reservation", "The provider handoff reservation receipt identity is invalid.")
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
