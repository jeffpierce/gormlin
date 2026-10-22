package credentialauthority

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type storedSource struct{ SourceRecord }
type storedReference struct {
	ReferenceID, AccountID, SourceID, State string
	Enabled                                 bool
	Revision, ResolverRevision              int64
	Generation                              *int64
}
type storedGrant struct {
	Grant
	Revision int64
}

func sameGenerationPointer(left, right *int64) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func replayAction(ctx context.Context, tx *ledger.WriteTx, commandID string, digest func() (string, error)) (Receipt, bool, error) {
	var storedDigest, receiptJSON string
	err := tx.QueryRow(ctx, `SELECT request_digest,receipt_json FROM credential_reference_actions WHERE command_id=?`, commandID).Scan(&storedDigest, &receiptJSON)
	if err == sql.ErrNoRows {
		return Receipt{}, false, nil
	}
	if err != nil {
		return Receipt{}, false, storageFailure("action_lookup")
	}
	actual, err := digest()
	if err != nil {
		return Receipt{}, true, err
	}
	if actual != storedDigest {
		return Receipt{}, true, conflictFailure("command_replay_digest")
	}
	if len(receiptJSON) > MaxReceiptBytes {
		return Receipt{}, true, storageFailure("action_receipt_bound")
	}
	var receipt Receipt
	if json.Unmarshal([]byte(receiptJSON), &receipt) != nil {
		return Receipt{}, true, storageFailure("action_receipt_decode")
	}
	return receipt, true, nil
}

func insertAction(ctx context.Context, tx *ledger.WriteTx, commandID string, digest func() (string, error), receipt Receipt, revision interface{ String() string }, expected int64, now time.Time) error {
	actual, err := digest()
	if err != nil {
		return err
	}
	b, err := json.Marshal(receipt)
	if err != nil || len(b) > MaxReceiptBytes {
		return validationFailure("action_receipt_bounded")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO credential_reference_actions(command_id,request_digest,action,config_revision,expected_revision,receipt_json,created_at) VALUES(?,?,?,?,?,?,?)`, commandID, actual, receipt.Action, revision.String(), expected, string(b), now.UTC().Format(time.RFC3339Nano)); err != nil {
		return storageFailure("action_insert")
	}
	return nil
}

func sourceExists(ctx context.Context, tx *ledger.WriteTx, id string) (bool, error) {
	var count int
	err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM credential_sources WHERE source_id=?`, id).Scan(&count)
	return count != 0, err
}
func referenceExists(ctx context.Context, tx *ledger.WriteTx, id string) (bool, error) {
	var count int
	err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM credential_references WHERE credential_reference_id=?`, id).Scan(&count)
	return count != 0, err
}

func allocateGeneration(ctx context.Context, tx *ledger.WriteTx, referenceID string) (int64, error) {
	var current int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(generation),0) FROM credential_generations WHERE credential_reference_id=?`, referenceID).Scan(&current); err != nil {
		return 0, err
	}
	if current < 0 || current == 9223372036854775807 {
		return 0, storageFailure("generation_overflow")
	}
	return current + 1, nil
}

func incrementRevision(value int64) (int64, error) {
	if value < 0 || value == 9223372036854775807 {
		return 0, storageFailure("revision_overflow")
	}
	return value + 1, nil
}

func grantRevisions(ctx context.Context, tx *ledger.WriteTx, referenceID string) (map[string]int64, error) {
	rows, err := tx.Query(ctx, `SELECT route_instance_id,execution_mode,grant_revision FROM credential_reference_grants WHERE credential_reference_id=?`, referenceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]int64)
	for rows.Next() {
		var route, mode string
		var revision int64
		if err := rows.Scan(&route, &mode, &revision); err != nil {
			return nil, err
		}
		result[route+"\x00"+mode] = revision
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func readSource(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, id string) (SourceRecord, error) {
	var source SourceRecord
	var ownership, locatorJSON string
	var enabled int
	err := tx.QueryRow(ctx, `SELECT source_id,account_id,kind,ownership,locator_json,revision,enabled FROM credential_sources WHERE source_id=?`, id).Scan(&source.SourceID, &source.AccountID, &source.Kind, &ownership, &locatorJSON, &source.Revision, &enabled)
	if err != nil {
		return SourceRecord{}, err
	}
	source.Ownership, source.Enabled = SourceOwnership(ownership), enabled != 0
	if len(locatorJSON) > MaxLocatorBytes || json.Unmarshal([]byte(locatorJSON), &source.Locator) != nil {
		return SourceRecord{}, sql.ErrNoRows
	}
	return source, nil
}

func readReference(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, id string) (storedReference, error) {
	var ref storedReference
	var enabled int
	var generation sql.NullInt64
	err := tx.QueryRow(ctx, `SELECT credential_reference_id,account_id,source_id,enabled,revision,current_generation,resolver_revision,state FROM credential_references WHERE credential_reference_id=?`, id).Scan(&ref.ReferenceID, &ref.AccountID, &ref.SourceID, &enabled, &ref.Revision, &generation, &ref.ResolverRevision, &ref.State)
	ref.Enabled = enabled != 0
	if generation.Valid {
		ref.Generation = &generation.Int64
	}
	return ref, err
}

func readGrant(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, referenceID, routeInstanceID string, mode string) (storedGrant, error) {
	var grant storedGrant
	err := tx.QueryRow(ctx, `SELECT route_instance_id,route_type_id,execution_mode,expected_credential_class,grant_revision FROM credential_reference_grants WHERE credential_reference_id=? AND route_instance_id=? AND execution_mode=?`, referenceID, routeInstanceID, mode).Scan(&grant.RouteInstanceID, &grant.RouteTypeID, &grant.Mode, &grant.ExpectedCredentialClass, &grant.Revision)
	return grant, err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func insertResolutionReceipt(ctx context.Context, tx *ledger.WriteTx, receipt Receipt) error {
	b, err := json.Marshal(receipt)
	if err != nil || len(b) > MaxReceiptBytes {
		return validationFailure("resolution_receipt_bounded")
	}
	var generation any
	if receipt.Generation != nil {
		generation = *receipt.Generation
	}
	if _, err := tx.Exec(ctx, `INSERT INTO credential_resolution_receipts(receipt_id,credential_reference_id,config_revision,generation,outcome,receipt_json,created_at) VALUES(?,?,?,?,?,?,?)`, receipt.ReceiptID, receipt.ReferenceID, receipt.ConfigRevision, generation, receipt.Outcome, string(b), receipt.CreatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
		return storageFailure("resolution_receipt_insert")
	}
	return nil
}

func readGeneration(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, referenceID string, generation int64) (*generationRow, error) {
	var row generationRow
	var auth, resolvedAt string
	var expires, pinID sql.NullString
	var pinRevision sql.NullInt64
	err := tx.QueryRow(ctx, `SELECT generation,source_id,source_revision,reference_revision,config_revision,fingerprint_key_id,fingerprint,resolver_revision,effective_auth_class,outcome,resolved_at,expires_at,pin_id,pin_revision FROM credential_generations WHERE credential_reference_id=? AND generation=?`, referenceID, generation).Scan(&row.Generation, &row.SourceID, &row.SourceRevision, &row.ReferenceRevision, &row.ConfigRevision, &row.FingerprintKeyID, &row.Fingerprint, &row.ResolverRevision, &auth, &row.Outcome, &resolvedAt, &expires, &pinID, &pinRevision)
	if err != nil {
		return nil, err
	}
	row.AuthClass = seam.AuthClass(auth)
	if pinID.Valid {
		row.PinID = pinID.String
	}
	if pinRevision.Valid {
		row.PinRevision = pinRevision.Int64
	}
	if expires.Valid {
		value, parseErr := time.Parse(time.RFC3339Nano, expires.String)
		if parseErr != nil {
			return nil, parseErr
		}
		row.ExpiresAt = &value
	}
	return &row, nil
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func nullableInt64(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}
