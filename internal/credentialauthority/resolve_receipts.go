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

// recordResolution logs a refused resolution. Resolution receipts are not
// stored: the log line is the record.
func (a *Authority) recordResolution(_ context.Context, receipt Receipt) error {
	a.noteResolution(receipt)
	a.logReceipt(receipt)
	return nil
}
