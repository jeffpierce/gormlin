package providerhost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *ModelAdmin) readRemoveIntent(ctx context.Context, r seam.ProviderModelRemove, principal seam.OpaqueID, digest string) (provideractivation.ProviderCommand, bool, error) {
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
	cmd, err := decodeRemoveIntent(r, principal, digest, savedPrincipal, savedDigest, raw)
	return cmd, true, err
}

func decodeRemoveIntent(r seam.ProviderModelRemove, principal seam.OpaqueID, digest, savedPrincipal, savedDigest, raw string) (provideractivation.ProviderCommand, error) {
	var cmd provideractivation.ProviderCommand
	if savedDigest != digest || savedPrincipal != string(principal) {
		return cmd, modelError(seam.CodeConfigConflict, "model_command_reused")
	}
	if len(raw) > maxModelIntentBytes || json.Unmarshal([]byte(raw), &cmd) != nil || cmd.Config.CommandID != r.CommandID ||
		cmd.Config.ExpectedRevision != r.ExpectedRevision || cmd.Config.Source != "gui" || cmd.Config.Endpoint == nil || cmd.Config.Endpoint.PrincipalID != principal {
		return provideractivation.ProviderCommand{}, modelError(seam.CodeRouteUnavailable, "model_intent_invalid")
	}
	for _, plan := range cmd.Credentials {
		if plan.Enroll != nil || plan.Register != nil || plan.Replace != nil || plan.RequalifyCurrent {
			return provideractivation.ProviderCommand{}, modelError(seam.CodeRouteUnavailable, "model_intent_invalid")
		}
	}
	return cmd, nil
}

func (a *ModelAdmin) saveRemoveIntent(ctx context.Context, r seam.ProviderModelRemove, principal seam.OpaqueID, digest string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	raw, err := json.Marshal(command)
	if err != nil || len(raw) > maxModelIntentBytes {
		return zero, modelError(seam.CodeConfigInvalid, "model_intent_capacity")
	}
	if _, err = decodeRemoveIntent(r, principal, digest, string(principal), digest, string(raw)); err != nil {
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
		return decodeRemoveIntent(r, principal, digest, savedPrincipal, savedDigest, savedRaw)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	var count int
	if tx.QueryRow(ctx, `SELECT count(*) FROM provider_model_commands`).Scan(&count) != nil || count >= 65536 {
		return zero, modelError(seam.CodeConfigInvalid, "model_command_capacity")
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_model_commands(command_id,principal_id,request_digest,command_json,created_at) VALUES(?,?,?,?,?)`, r.CommandID, principal, digest, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_unavailable")
	}
	if err = tx.Commit(); err != nil {
		return zero, modelError(seam.CodeLedgerBusy, "model_intent_commit_unconfirmed")
	}
	return command, nil
}
