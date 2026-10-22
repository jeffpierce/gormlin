package credentialauthority

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	disabledFingerprintKeyID = "disabled-v1"
	disabledFingerprintValue = "0000000000000000000000000000000000000000000000000000000000000000"
)

type generationRow struct {
	Generation                                              int64
	SourceID, ConfigRevision, FingerprintKeyID, Fingerprint string
	SourceRevision, ReferenceRevision, ResolverRevision     int64
	AuthClass                                               seam.AuthClass
	Outcome                                                 string
	ExpiresAt                                               *time.Time
	PinID                                                   string
	PinRevision                                             int64
}

func (a *Authority) Resolve(ctx context.Context, request ResolveRequest) (Resolved, error) {
	target := ResolveTarget{
		ReferenceID: request.ReferenceID, AccountID: request.AccountID,
		RouteInstanceID: request.RouteInstanceID, RouteTypeID: request.RouteTypeID,
		Mode: request.Mode, ExpectedCredentialClass: request.ExpectedCredentialClass,
		ExpectedSourceRevision:    request.ExpectedSourceRevision,
		ExpectedReferenceRevision: request.ExpectedReferenceRevision,
		ExpectedGrantRevision:     request.ExpectedGrantRevision,
		ExpectedGeneration:        request.ExpectedGeneration,
		HistoricalGeneration:      request.HistoricalGeneration,
	}
	prepared, err := a.PrepareActivation(ctx, ActivationPlan{ConfigRevision: request.ConfigRevision, Target: target})
	if err != nil {
		return Resolved{}, a.validationFailureReceipt(ctx, request, err)
	}
	tx, err := a.beginWrite(ctx)
	if err != nil {
		prepared.Discard()
		return Resolved{}, err
	}
	receipt, err := a.ApplyPreparedTx(ctx, tx, prepared)
	if err != nil {
		_ = tx.Rollback()
		prepared.Discard()
		return Resolved{}, err
	}
	if err := tx.Commit(); err != nil {
		prepared.Discard()
		return Resolved{}, storageFailure("resolve_commit")
	}
	a.logReceipt(receipt)
	return finalizePrepared(prepared)
}

func wipeFingerprintInput(input []byte) {
	for index := range input {
		input[index] = 0
	}
}
