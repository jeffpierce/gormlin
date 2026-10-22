package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateNativeContinuation(ctx context.Context, tx *ledger.WriteTx, accepted seam.UsageAttribution, actual seam.ContinuationDecision, session *seam.ProviderSession) error {
	if actual.Mode != seam.ContinuationEmpty && actual.Mode != seam.ContinuationImport && actual.Mode != seam.ContinuationResume {
		return errors.New("effective native continuation mode is invalid")
	}
	if actual.SourceHead != accepted.HeadID || actual.SourceGeneration != accepted.Generation ||
		actual.CredentialSource != accepted.CredentialSource || actual.NativeHome.Validate() != nil ||
		actual.NativeHome.AccountID != accepted.SelectedBinding.AccountID {
		return errors.New("effective native continuation does not match accepted usage attribution")
	}
	if actual.Mode != seam.ContinuationResume {
		return nil
	}
	if actual.SourceReceipt == "" || actual.SourceReceipt != accepted.SourceReceiptID || actual.Session == nil || session == nil ||
		actual.Session.ProviderSessionID == "" || actual.Session.ProviderSessionID != session.ProviderSessionID {
		return errors.New("effective native resume has no accepted same-source session")
	}
	var raw string
	err := tx.QueryRow(ctx, `SELECT receipt_json FROM receipts WHERE receipt_id=?`, string(actual.SourceReceipt)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("effective native continuation source receipt is unavailable")
	}
	if err != nil {
		return err
	}
	var receipt seam.Receipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return err
	}
	if receipt.ReceiptID != actual.SourceReceipt || receipt.ActualBinding == nil || !seam.SameNativeSelection(accepted.SelectedBinding, *receipt.ActualBinding) ||
		receipt.ProviderSession == nil || receipt.ProviderSession.ProviderSessionID != actual.Session.ProviderSessionID ||
		receipt.Continuation == nil || receipt.Continuation.CredentialSource != accepted.CredentialSource {
		return errors.New("effective native continuation source receipt does not match accepted account, route, or credential")
	}
	if !seam.SameNativeRouteModelSelection(accepted.SelectedRouteModel, receipt.ActualRouteModel) {
		return errors.New("effective native continuation source route model does not match accepted usage attribution")
	}
	return nil
}
