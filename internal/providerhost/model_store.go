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

const maxModelIntentBytes = 2 << 20

// ModelCommandMigration stores sanitized trusted commands, not credentials or
// resolved handles. Keeping the original graph prevents a retry from rebasing.
func ModelCommandMigration() ledger.Migration {
	return ledger.Migration{Version: 39, Name: "provider-model-commands", SQL: []string{
		`CREATE TABLE provider_model_commands (
		 command_id TEXT PRIMARY KEY,
		 principal_id TEXT NOT NULL,
		 request_digest TEXT NOT NULL,
		 command_json TEXT NOT NULL CHECK(length(command_json) <= 2097152),
		 created_at TEXT NOT NULL
		)`,
	}}
}

func (a *ModelAdmin) readModelIntent(ctx context.Context, r seam.ProviderModelAdd, principal seam.OpaqueID, digest string) (provideractivation.ProviderCommand, bool, error) {
	var zero provideractivation.ProviderCommand
	tx, err := a.db.BeginRead(ctx)
	if err != nil {
		return zero, false, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	defer tx.Close()
	var savedPrincipal, savedDigest, raw string
	err = tx.QueryRow(ctx, `SELECT principal_id,request_digest,command_json FROM provider_model_commands WHERE command_id=?`, r.CommandID).Scan(&savedPrincipal, &savedDigest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	if savedDigest == legacyModelRequestDigest(r, principal) && savedPrincipal == string(principal) {
		savedDigest = digest // Migration-39 add records predate operation namespacing.
	}
	cmd, err := decodeModelIntent(r, principal, digest, savedPrincipal, savedDigest, raw)
	return cmd, true, err
}

func decodeModelIntent(r seam.ProviderModelAdd, principal seam.OpaqueID, digest, savedPrincipal, savedDigest, raw string) (provideractivation.ProviderCommand, error) {
	var cmd provideractivation.ProviderCommand
	if savedDigest != digest || savedPrincipal != string(principal) {
		return cmd, modelError(seam.CodeConfigConflict, "model_command_reused")
	}
	if len(raw) > maxModelIntentBytes || json.Unmarshal([]byte(raw), &cmd) != nil || cmd.Config.CommandID != r.CommandID ||
		cmd.Config.ExpectedRevision != r.ExpectedRevision || cmd.Config.Source != "gui" || cmd.Config.Endpoint == nil || cmd.Config.Endpoint.PrincipalID != principal {
		return provideractivation.ProviderCommand{}, modelError(seam.CodeRouteUnavailable, "model_intent_invalid")
	}
	// This narrow operation never stores source enrollment/replacement material.
	for _, plan := range cmd.Credentials {
		if plan.Enroll != nil || plan.Register != nil || plan.Replace != nil || plan.RequalifyCurrent {
			return provideractivation.ProviderCommand{}, modelError(seam.CodeRouteUnavailable, "model_intent_invalid")
		}
	}
	return cmd, nil
}

func (a *ModelAdmin) saveModelIntent(ctx context.Context, r seam.ProviderModelAdd, principal seam.OpaqueID, digest string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	raw, err := json.Marshal(command)
	if err != nil || len(raw) > maxModelIntentBytes {
		return zero, modelError(seam.CodeConfigInvalid, "model_intent_capacity")
	}
	if _, err = decodeModelIntent(r, principal, digest, string(principal), digest, string(raw)); err != nil {
		return zero, err
	}
	tx, err := a.db.BeginWrite(ctx)
	if err != nil {
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	defer tx.Rollback()
	var savedPrincipal, savedDigest, savedRaw string
	err = tx.QueryRow(ctx, `SELECT principal_id,request_digest,command_json FROM provider_model_commands WHERE command_id=?`, r.CommandID).Scan(&savedPrincipal, &savedDigest, &savedRaw)
	if err == nil {
		if savedDigest == legacyModelRequestDigest(r, principal) && savedPrincipal == string(principal) {
			savedDigest = digest
		}
		return decodeModelIntent(r, principal, digest, savedPrincipal, savedDigest, savedRaw)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	var count int
	if tx.QueryRow(ctx, `SELECT count(*) FROM provider_model_commands`).Scan(&count) != nil || count >= 65536 {
		return zero, modelError(seam.CodeConfigInvalid, "model_command_capacity")
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_model_commands(command_id,principal_id,request_digest,command_json,created_at) VALUES(?,?,?,?,?)`,
		r.CommandID, principal, digest, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	if err = tx.Commit(); err != nil {
		// No provider action has occurred. A later retry reads this exact ID to
		// determine whether the intent transaction committed.
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_commit_unconfirmed")
	}
	return command, nil
}
