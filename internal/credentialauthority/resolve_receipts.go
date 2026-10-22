package credentialauthority

import "context"

func (a *Authority) resolutionHold(ctx context.Context, request ResolveRequest, holdID, message string) error {
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.HoldID, receipt.Outcome = request.ReferenceID, request.AccountID, holdID, "held"
	if err := a.recordResolution(ctx, receipt); err != nil {
		return storageFailure("resolution_receipt_commit")
	}
	return holdError(holdID, message, "credential resolution is held")
}
func (a *Authority) resolutionUnavailable(ctx context.Context, request ResolveRequest, cause string) error {
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.Outcome = request.ReferenceID, request.AccountID, "unavailable"
	if err := a.recordResolution(ctx, receipt); err != nil {
		return storageFailure("resolution_receipt_commit")
	}
	return unavailableFailure(cause)
}
func (a *Authority) resolutionWrongLane(ctx context.Context, request ResolveRequest) error {
	return a.resolutionWrongLaneOutcome(ctx, request, "wrong_lane")
}
func (a *Authority) resolutionWrongLaneOutcome(ctx context.Context, request ResolveRequest, outcome string) error {
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.Outcome = request.ReferenceID, request.AccountID, outcome
	if err := a.recordResolution(ctx, receipt); err != nil {
		return storageFailure("resolution_receipt_commit")
	}
	return wrongLaneFailure()
}

func (a *Authority) resolutionMissingGrant(ctx context.Context, request ResolveRequest) error {
	return a.resolutionWrongLaneOutcome(ctx, request, "missing_grant")
}

func (a *Authority) resolutionRejected(ctx context.Context, request ResolveRequest) error {
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.Outcome = request.ReferenceID, request.AccountID, "rejected"
	if err := a.recordResolution(ctx, receipt); err != nil {
		return storageFailure("resolution_receipt_commit")
	}
	return authRejectedFailure()
}

func (a *Authority) resolutionConflict(ctx context.Context, request ResolveRequest, cause string) error {
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.Outcome = request.ReferenceID, request.AccountID, "conflict"
	if err := a.recordResolution(ctx, receipt); err != nil {
		return storageFailure("resolution_receipt_commit")
	}
	return conflictFailure(cause)
}

func (a *Authority) recordResolution(ctx context.Context, receipt Receipt) error {
	tx, err := a.beginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertResolutionReceipt(ctx, tx, receipt); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.logReceipt(receipt)
	return nil
}
