package credentialauthority

import (
	"context"
	"encoding/json"
)

// ReadResolverDiagnostics reads each reference's last durable resolution
// receipt. It observes no source, performs no refresh and writes nothing.
// Receipt is a closed metadata type with no locator, fingerprint or material.
func (a *Authority) ReadResolverDiagnostics(ctx context.Context) ([]Receipt, error) {
	tx, err := a.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	// This is an append-only rowid table. Insertion order identifies the last
	// durable outcome even when the wall clock steps back or timestamps tie.
	rows, err := tx.Query(ctx, `WITH ranked AS (
	 SELECT credential_reference_id,receipt_json,
	 ROW_NUMBER() OVER (PARTITION BY credential_reference_id ORDER BY rowid DESC) AS position
	 FROM credential_resolution_receipts)
	 SELECT receipt_json FROM ranked WHERE position=1 ORDER BY credential_reference_id`)
	if err != nil {
		return nil, storageFailure("resolution_diagnostics_read")
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, storageFailure("resolution_diagnostics_read")
		}
		var receipt Receipt
		if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
			return nil, storageFailure("resolution_diagnostics_decode")
		}
		out = append(out, receipt)
	}
	if rows.Err() != nil {
		return nil, storageFailure("resolution_diagnostics_read")
	}
	return out, nil
}
