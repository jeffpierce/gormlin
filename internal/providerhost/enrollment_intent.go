package providerhost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxEnrollmentIntentBytes = 2 << 20

// EnrollmentCommandMigration is a pure descriptor. Boot owns registration so
// older migration consumers do not acquire an implicit gap in their catalogs.
func EnrollmentCommandMigration() ledger.Migration {
	return ledger.Migration{Version: 40, Name: "provider-enrollment-commands", SQL: []string{
		`CREATE TABLE provider_enrollment_commands (
 command_id TEXT PRIMARY KEY,
 principal_id TEXT NOT NULL,
 request_digest TEXT NOT NULL,
 command_json TEXT NOT NULL CHECK(length(command_json) <= 2097152),
 created_at TEXT NOT NULL
)`,
	}}
}

func (a *EnrollmentAdmin) readEnrollmentIntent(ctx context.Context, request seam.ProviderEnrollment, endpoint seam.SurfaceEndpoint, digest string) (provideractivation.ProviderCommand, bool, error) {
	var zero provideractivation.ProviderCommand
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return zero, false, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	defer tx.Close()
	var principal, savedDigest, raw string
	err = tx.QueryRow(ctx, `SELECT principal_id,request_digest,command_json FROM provider_enrollment_commands WHERE command_id=?`, request.CommandID).Scan(&principal, &savedDigest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	return decodeEnrollmentIntent(request, endpoint, digest, principal, savedDigest, raw)
}

func decodeEnrollmentIntent(request seam.ProviderEnrollment, endpoint seam.SurfaceEndpoint, digest, principal, savedDigest, raw string) (provideractivation.ProviderCommand, bool, error) {
	var command provideractivation.ProviderCommand
	if savedDigest != digest || principal != string(endpoint.PrincipalID) {
		return command, true, enrollmentError(seam.CodeConfigConflict, "enrollment_command_reused")
	}
	if len(raw) > maxEnrollmentIntentBytes || json.Unmarshal([]byte(raw), &command) != nil || command.Config.CommandID != request.CommandID ||
		command.Config.ExpectedRevision != request.ExpectedRevision || command.Config.Source != "gui" || command.Config.Endpoint == nil || command.Config.Endpoint.PrincipalID != endpoint.PrincipalID {
		return provideractivation.ProviderCommand{}, true, enrollmentError(seam.CodeRouteUnavailable, "enrollment_intent_invalid")
	}
	foundEnroll, foundRegister := false, false
	for _, plan := range command.Credentials {
		foundEnroll = foundEnroll || plan.Enroll != nil
		foundRegister = foundRegister || plan.Register != nil
	}
	if !foundEnroll || !foundRegister {
		return provideractivation.ProviderCommand{}, true, enrollmentError(seam.CodeRouteUnavailable, "enrollment_intent_invalid")
	}
	return command, true, nil
}

func (a *EnrollmentAdmin) saveEnrollmentIntent(ctx context.Context, request seam.ProviderEnrollment, endpoint seam.SurfaceEndpoint, digest string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	raw, err := json.Marshal(command)
	if err != nil || len(raw) > maxEnrollmentIntentBytes {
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
		command, _, decodeErr := decodeEnrollmentIntent(request, endpoint, digest, principal, savedDigest, savedRaw)
		return command, decodeErr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM provider_enrollment_commands`).Scan(&count); err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	if count >= 65536 {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeConfigInvalid, "enrollment_intent_capacity")
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_enrollment_commands(command_id,principal_id,request_digest,command_json,created_at) VALUES(?,?,?,?,?)`,
		request.CommandID, endpoint.PrincipalID, digest, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_unavailable")
	}
	if err = tx.Commit(); err != nil {
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeLedgerBusy, "enrollment_intent_commit_unknown")
	}
	return command, nil
}
