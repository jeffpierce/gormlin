package providerhost

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AccountAdmin owns gormlin.provider.account.update.v1: disable, enable,
// remove, and key replacement on one already-enrolled account. It builds the
// whole next provider graph from the current authority and hands it to the
// same activation owner every other provider mutation uses, so runtime,
// payer lanes and credential generations move together or not at all.
type AccountAdmin struct {
	db        *ledger.Ledger
	config    *config.Authority
	resources *Resources
	log       *slog.Logger
	gate      chan struct{}
	verifyKey keyVerifier
	// applyOverride replaces the activation call for the witness harness only
	// (accounts_witness_export_test.go); production leaves it nil.
	applyOverride func(context.Context, provideractivation.ProviderCommand) (config.ProviderCommandReceipt, error)
}

// NewAccountAdmin returns the account update owner.
func NewAccountAdmin(db *ledger.Ledger, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderAccountAdmin {
	if log == nil {
		log = slog.Default()
	}
	return &AccountAdmin{db: db, config: authority, resources: resources, log: log, gate: make(chan struct{}, 1), verifyKey: listModelsWithKey}
}

// accountUpdateAttempts rebases onto a concurrently published revision rather
// than refusing the operator (the config/control_current.go stale-retry
// pattern): the request names one account and one action, never a revision
// of the whole graph.
const accountUpdateAttempts = 4

func (a *AccountAdmin) UpdateProviderAccount(ctx context.Context, request seam.ProviderAccountUpdate, endpoint seam.SurfaceEndpoint) (seam.ProviderAccountUpdateReply, error) {
	secret := []byte(request.Secret)
	request.Secret = ""
	defer zeroSecret(secret)
	var out seam.ProviderAccountUpdateReply
	if ctx == nil || a == nil || a.config == nil || a.resources == nil || a.resources.Activation == nil || a.resources.Runtime == nil || a.resources.Credentials == nil {
		return out, accountError(seam.CodeRouteUnavailable, "account_admin_unavailable")
	}
	if err := validateAccountUpdate(request, len(secret), endpoint); err != nil {
		return out, err
	}
	ctx, finish, err := a.resources.beginPreparation(ctx)
	if err != nil {
		return out, accountError(seam.CodeRouteUnavailable, "account_admin_unavailable")
	}
	defer finish()
	select {
	case a.gate <- struct{}{}:
		defer func() { <-a.gate }()
	case <-ctx.Done():
		return out, accountError(seam.CodeCancelled, "account_command_cancelled")
	}
	started := time.Now()
	a.log.Info("provider account update admitted", "module", "config", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "action", request.Action, "expected_revision", request.ExpectedRevision)
	var plan accountUpdatePlan
	for attempt := 1; ; attempt++ {
		snapshot, readErr := a.config.Read(ctx)
		if readErr != nil || snapshot.Config.Providers == nil {
			return out, accountError(seam.CodeRouteUnavailable, "account_configuration_unavailable")
		}
		if request.ExpectedRevision != 0 && snapshot.Revision != request.ExpectedRevision {
			a.log.Info("provider account update rebased onto current configuration", "module", "config", "command_id", request.CommandID,
				"account_id", request.AccountID, "expected_revision", request.ExpectedRevision, "current_revision", snapshot.Revision)
		}
		plan, err = a.planAccountUpdate(ctx, snapshot, request, secret, endpoint)
		if err != nil {
			a.logRefusal(request, err, time.Since(started))
			return out, err
		}
		if plan.beforeApply != nil {
			if err := plan.beforeApply(ctx); err != nil {
				a.logRefusal(request, err, time.Since(started))
				return out, err
			}
		}
		apply := a.resources.Activation.ApplyProviders
		if a.applyOverride != nil {
			apply = a.applyOverride
		}
		receipt, applyErr := apply(ctx, plan.command)
		if applyErr == nil {
			if plan.settle != nil {
				plan.settle()
			}
			if receipt.CommandID != request.CommandID || receipt.Outcome != "applied" || receipt.ReceiptID == "" {
				a.log.Warn("provider account update receipt unconfirmed", "module", "config", "receipt", true, "command_id", request.CommandID,
					"account_id", request.AccountID, "action", request.Action, "outcome", receipt.Outcome)
				return out, accountError(seam.CodeRouteUnavailable, "account_receipt_unconfirmed")
			}
			out = seam.ProviderAccountUpdateReply{SchemaVersion: seam.ProviderAccountUpdateSchema, CommandID: request.CommandID,
				AccountID: request.AccountID, Action: request.Action, ReceiptID: receipt.ReceiptID, ResultingRevision: receipt.ResultingRevision,
				KeyVerified: plan.keyVerified, KeyCause: plan.keyCause, ModelCount: plan.modelCount, Notices: append([]string{}, plan.notices...),
				RouteNotices: plan.routeNotices}
			a.logModelInvalidation(ctx, request, plan, receipt.ResultingRevision)
			break
		}
		code, cause := enrollmentFailureCategory(applyErr)
		// The stored key must never move without the activation that carries
		// it: undo the material step before rebasing or reporting.
		if err := a.rollbackKey(ctx, request, plan, cause); err != nil {
			return out, err
		}
		if code == string(seam.CodeConfigStale) && attempt < accountUpdateAttempts {
			a.log.Warn("provider account update observed a newer configuration; rebasing", "module", "config", "command_id", request.CommandID,
				"account_id", request.AccountID, "action", request.Action, "attempt", attempt, "cause", cause)
			continue
		}
		a.log.Warn("provider account update activation failed", "module", "config", "receipt", true, "command_id", request.CommandID,
			"account_id", request.AccountID, "action", request.Action, "error_code", code, "cause", cause, "attempt", attempt,
			"elapsed_ms", time.Since(started).Milliseconds())
		return out, accountActivationError(applyErr, cause)
	}
	a.afterApplied(ctx, request, plan, &out)
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	topology, readErr := NewAdminReader(a.config, a.resources).ReadProviderTopology(readCtx)
	if readErr != nil {
		a.log.Warn("provider account update applied; topology readback unavailable", "module", "config", "command_id", request.CommandID,
			"account_id", request.AccountID, "receipt_id", out.ReceiptID)
		return out, accountError(seam.CodeRouteUnavailable, "account_readback_unavailable")
	}
	out.Topology = topology
	a.log.Info("provider account update applied", "module", "config", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "action", request.Action, "receipt_id", out.ReceiptID, "resulting_revision", out.ResultingRevision,
		"runtime_revision", topology.RuntimeRevision, "runtime_state", topology.RuntimeState, "account_routes", plan.routes,
		"route_availability", accountRouteAvailability(topology, plan.routes),
		"notices", out.Notices, "route_notices", len(out.RouteNotices), "sign_in_location", out.SignInLocation,
		"key_verified", out.KeyVerified, "key_cause", out.KeyCause, "elapsed_ms", time.Since(started).Milliseconds())
	return out, nil
}

func (a *AccountAdmin) logRefusal(request seam.ProviderAccountUpdate, err error, elapsed time.Duration) {
	code, cause := enrollmentFailureCategory(err)
	a.log.Warn("provider account update refused", "module", "config", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "action", request.Action, "error_code", code, "cause", cause, "elapsed_ms", elapsed.Milliseconds())
}

func validateAccountUpdate(request seam.ProviderAccountUpdate, secretLength int, endpoint seam.SurfaceEndpoint) error {
	if !enrollmentText(string(request.CommandID)) || !enrollmentText(request.AccountID) || !request.Action.Valid() || !endpointValid(endpoint) {
		return accountError(seam.CodeProtocolUnqualified, "account_request_invalid")
	}
	if request.Action == seam.ProviderAccountReplaceKey {
		if secretLength == 0 {
			return accountError(seam.CodeProtocolUnqualified, "account_key_missing")
		}
		if secretLength > maxReplacementKeyBytes {
			return accountError(seam.CodeProtocolUnqualified, "account_key_too_large")
		}
	} else if secretLength != 0 {
		return accountError(seam.CodeProtocolUnqualified, "account_request_invalid")
	}
	return nil
}

func zeroSecret(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
