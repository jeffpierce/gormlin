package providerhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"syscall"
)

var apiKeyRejected = errors.New("provider rejected the selected key")

// NewAPIKeyConnector shares the canonical route enroller and sole material owner.
func NewAPIKeyConnector(db *ledger.Ledger, authority *config.Authority, resources *Resources, endpoint seam.SurfaceEndpoint, log *slog.Logger) seam.APIKeyConnector {
	admin := NewProviderRouteEnrollmentAdmin(db, authority, resources, log).(*EnrollmentAdmin)
	connect := func(ctx context.Context, request seam.APIKeyConnectRequest, secret []byte, list seam.APIKeyModelLister) (seam.APIKeyConnectReply, error) {
		route, ok := apiKeyRoute(request.Provider)
		base, baseOK := apiKeyBase(route)
		kind := apiKeyEnrollmentSourceKind(request.Provider)
		out := seam.APIKeyConnectReply{SchemaVersion: seam.OnboardingAPIKeySchema, CommandID: request.CommandID, AccountID: request.AccountID, BillingLaneID: request.BillingLaneID, RouteInstanceID: request.RouteInstanceID, CredentialReferenceID: request.CredentialReferenceID, CredentialSourceID: request.CredentialSourceID, Provider: request.Provider, RouteTypeID: route, Models: []seam.ProviderModel{}, Status: "failed"}
		if !ok || !baseOK || !protectedSourceWired(route, kind) {
			return out, apiKeyRefusal(seam.CodeProtocolUnqualified, "api_key_provider_unregistered", seam.RefusalTargetNotFound)
		}
		if err := admin.refuseDuplicateAPIKey(ctx, request.Provider, route, request.CredentialSourceID, request.AccountID, request.CommandID, secret); err != nil {
			return out, err
		}
		enrollment := seam.ProviderRouteEnrollment{CommandID: request.CommandID, RouteTypeID: route, ExecutionMode: seam.ExecutionModeOrdinary, AccountID: request.AccountID, AccountLabel: request.AccountLabel, AccountPurpose: request.AccountPurpose, BillingLaneID: request.BillingLaneID, BillingLaneLabel: request.BillingLaneLabel, RouteInstanceID: request.RouteInstanceID, RouteLabel: request.RouteLabel, CredentialSourceID: request.CredentialSourceID, CredentialSourceKind: kind, CredentialReferenceID: request.CredentialReferenceID, BaseURL: base}
		keyHash := sha256.Sum256(secret)
		intentHash := sha256.Sum256([]byte(seam.OnboardingAPIKeySchema + "/connect/" + routeEnrollmentDigest(enrollment, endpoint) + "/" + hex.EncodeToString(keyHash[:])))
		inventory := seam.APIKeyInventory{Models: []seam.ProviderModel{}, Cause: "inventory_not_observed"}
		before := func(op context.Context) error {
			if resources == nil || resources.ProtectedMaterial == nil {
				return apiKeyRefusal(seam.CodeCredentialUnavailable, "api_key_material_store_unavailable", seam.RefusalCredentialUnavailable)
			}
			admin.log.Info("api key connect storing exact selected source", "module", "providerhost", "command_id", request.CommandID, "account_id", request.AccountID, "route_instance_id", request.RouteInstanceID, "credential_source_id", request.CredentialSourceID)
			if err := resources.ProtectedMaterial.PutAPIKeyForEnrollment(op, request.CredentialSourceID, request.AccountID, string(request.Provider), route, secret); err != nil {
				if op.Err() != nil {
					return op.Err()
				}
				cause := "api_key_material_store_unavailable"
				var material *credentialauthority.MaterialEnrollmentError
				if errors.As(err, &material) {
					cause = material.Cause
				}
				code := seam.CodeCredentialUnavailable
				if cause == "api_key_material_storage_unavailable" || cause == "api_key_material_insert_failed" || cause == "api_key_material_commit_unknown" {
					code = seam.CodeLedgerBusy
				}
				var errno syscall.Errno
				errors.As(err, &errno)
				sqliteCode := 0
				var driver interface{ Code() int }
				if errors.As(err, &driver) {
					sqliteCode = driver.Code()
				}
				admin.log.Warn("api key material effect failed", "module", "providerhost", "command_id", request.CommandID,
					"cause", cause, "errno", int(errno), "storage_code", sqliteCode)
				return &apiKeyMaterialFailure{apiKeyRefusal(code, cause, seam.RefusalCredentialUnavailable), err}
			}
			if list != nil {
				var err error
				inventory, err = list(op)
				if err != nil {
					return err
				}
			}
			if inventory.AuthRejected {
				return apiKeyRejected
			}
			return nil
		}
		receipt, err := admin.enrollProviderRoute(ctx, enrollment, endpoint, hex.EncodeToString(intentHash[:]), before)
		if err != nil {
			code, cause := enrollmentFailureCategory(err)
			if errors.Is(err, apiKeyRejected) {
				cause = inventory.Cause
				out.Cause = cause
				admin.log.Warn("api key connect failed", "module", "providerhost", "command_id", request.CommandID, "provider", request.Provider, "cause", cause)
				return out, nil
			}
			admin.log.Warn("api key connect failed", "module", "providerhost", "command_id", request.CommandID, "provider", request.Provider, "cause", cause, "error_code", code)
			return out, err
		}
		out.Status = "connected"
		out.ReceiptID = receipt.ReceiptID
		out.ResultingRevision = receipt.ResultingRevision
		out.Models = append(out.Models, inventory.Models...)
		out.InventoryObserved = inventory.Observed
		out.Cause = inventory.Cause
		admin.log.Info("api key connected", "module", "providerhost", "command_id", request.CommandID, "provider", request.Provider, "account_id", request.AccountID, "route_instance_id", request.RouteInstanceID, "inventory_observed", inventory.Observed, "model_count", len(inventory.Models))
		return out, nil
	}
	return seam.APIKeyConnector{Connect: connect, Track: func(id seam.OpaqueID) (context.Context, func()) { return admin.TrackConnection(id, endpoint) }, Cancel: func(ctx context.Context, id seam.OpaqueID) (seam.ConnectionCancelReply, error) {
		return admin.CancelConnection(ctx, id, endpoint)
	}, Close: admin.cancelConnections}

}

// Safe protocol cause and original driver/OS cause remain available independently.
type apiKeyMaterialFailure struct {
	typed error
	err   error
}

func (e *apiKeyMaterialFailure) Error() string   { return e.typed.Error() }
func (e *apiKeyMaterialFailure) Unwrap() []error { return []error{e.typed, e.err} }
