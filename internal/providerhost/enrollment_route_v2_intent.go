package providerhost

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func routeEnrollmentDigest(request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint) string {
	// The browser/window generation and the configuration revision are not part
	// of the operator's account-connection intent. Both can change while an
	// accepted command is being observed or retried.
	request.ExpectedRevision = 0
	raw, _ := json.Marshal(struct {
		Schema    string
		Request   seam.ProviderRouteEnrollment
		Principal seam.OpaqueID
	}{seam.ProviderRouteEnrollmentSchema, request, endpoint.PrincipalID})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (a *EnrollmentAdmin) readRouteEnrollmentIntent(ctx context.Context, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint, digest string) (provideractivation.ProviderCommand, bool, error) {
	var command provideractivation.ProviderCommand
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return command, false, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	defer tx.Close()
	var principal, savedDigest, raw string
	err = tx.QueryRow(ctx, `SELECT principal_id,request_digest,command_json FROM provider_enrollment_commands WHERE command_id=?`, request.CommandID).Scan(&principal, &savedDigest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return command, false, nil
	}
	if err != nil {
		return command, false, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	if savedDigest != digest || principal != string(endpoint.PrincipalID) {
		return command, true, enrollmentError(seam.CodeConfigConflict, "enrollment_command_reused")
	}
	if json.Unmarshal([]byte(raw), &command) != nil || !validRouteEnrollmentCommand(command, request, endpoint) {
		return provideractivation.ProviderCommand{}, true, enrollmentError(seam.CodeRouteUnavailable, "enrollment_intent_invalid")
	}
	return command, true, nil
}

func (a *EnrollmentAdmin) saveRouteEnrollmentIntent(ctx context.Context, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint, digest string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	raw, err := json.Marshal(command)
	if err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeConfigInvalid, "enrollment_intent_capacity")
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	defer tx.Rollback()
	var principal, savedDigest, savedRaw string
	err = tx.QueryRow(ctx, `SELECT principal_id,request_digest,command_json FROM provider_enrollment_commands WHERE command_id=?`, request.CommandID).Scan(&principal, &savedDigest, &savedRaw)
	if err == nil {
		if principal != string(endpoint.PrincipalID) || savedDigest != digest || savedRaw == "" {
			return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeConfigConflict, "enrollment_command_reused")
		}
		var saved provideractivation.ProviderCommand
		if json.Unmarshal([]byte(savedRaw), &saved) != nil || !validRouteEnrollmentCommand(saved, request, endpoint) {
			return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeRouteUnavailable, "enrollment_intent_invalid")
		}
		return saved, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_enrollment_commands(command_id,principal_id,request_digest,command_json,created_at) VALUES(?,?,?,?,?)`, request.CommandID, endpoint.PrincipalID, digest, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	if err = tx.Commit(); err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_commit_unknown")
	}
	return command, nil
}

func validRouteEnrollmentCommand(command provideractivation.ProviderCommand, request seam.ProviderRouteEnrollment, endpoint seam.SurfaceEndpoint) bool {
	if command.Config.CommandID != request.CommandID || command.Config.Source != "gui" || command.Config.Endpoint == nil || command.Config.Endpoint.PrincipalID != endpoint.PrincipalID || len(command.RouteGrantRevisions[request.RouteInstanceID]) != 1 || command.RouteGrantRevisions[request.RouteInstanceID][request.ExecutionMode] != 1 || routeBindingCount(command.Config.Desired.Bindings, request.RouteInstanceID) != 0 {
		return false
	}
	requestRoute, ok := enrollmentRouteForRequest(routeEnrollmentLegacy(request))
	if !ok {
		return false
	}
	routeFound := false
	for _, route := range command.Config.Desired.Routes {
		if route.ID == request.RouteInstanceID && route.AccountID == request.AccountID && route.TypeID == requestRoute.descriptor.ID && route.CredentialID == request.CredentialReferenceID && route.BillingLaneID == request.BillingLaneID && len(route.Modes) == 1 && route.Modes[0] == request.ExecutionMode {
			routeFound = true
			break
		}
	}
	if !routeFound {
		return false
	}
	for _, plan := range command.Credentials {
		if plan.Target.ReferenceID != request.CredentialReferenceID || plan.Enroll == nil || plan.Register == nil || plan.Enroll.SourceID != request.CredentialSourceID || plan.Enroll.AccountID != request.AccountID || plan.Register.ReferenceID != request.CredentialReferenceID {
			continue
		}
		return len(plan.Register.Grants) == 1 && plan.Register.Grants[0].RouteInstanceID == request.RouteInstanceID && plan.Register.Grants[0].Mode == request.ExecutionMode && plan.Register.Grants[0].RouteTypeID == requestRoute.descriptor.ID
	}
	return false
}

func routeBindingCount(bindings []providerconfig.Binding, routeID string) int {
	count := 0
	for _, binding := range bindings {
		if binding.RouteID == routeID && binding.Enabled {
			count++
		}
	}
	return count
}
