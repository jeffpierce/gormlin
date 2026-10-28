package credentialauthority

import "context"

// resolutionOutcome logs one refused resolution (the log line is its receipt)
// and notes it for diagnostics. Nothing is stored, so nothing here can fail.
func (a *Authority) resolutionOutcome(ctx context.Context, request ResolveRequest, outcome, holdID string) {
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.Outcome, receipt.HoldID = request.ReferenceID, request.AccountID, outcome, holdID
	a.recordResolution(ctx, receipt)
}

func (a *Authority) resolutionHold(ctx context.Context, request ResolveRequest, holdID, message string) error {
	a.resolutionOutcome(ctx, request, "held", holdID)
	return holdError(holdID, message, "credential resolution is held")
}
func (a *Authority) resolutionUnavailable(ctx context.Context, request ResolveRequest, cause string) error {
	a.resolutionOutcome(ctx, request, "unavailable", "")
	return unavailableFailure(cause)
}
func (a *Authority) resolutionWrongLane(ctx context.Context, request ResolveRequest) error {
	a.resolutionOutcome(ctx, request, "wrong_lane", "")
	return wrongLaneFailure()
}
func (a *Authority) resolutionMissingGrant(ctx context.Context, request ResolveRequest) error {
	a.resolutionOutcome(ctx, request, "missing_grant", "")
	return wrongLaneFailure()
}
func (a *Authority) resolutionRejected(ctx context.Context, request ResolveRequest) error {
	a.resolutionOutcome(ctx, request, "rejected", "")
	return authRejectedFailure()
}
func (a *Authority) resolutionConflict(ctx context.Context, request ResolveRequest, cause string) error {
	a.resolutionOutcome(ctx, request, "conflict", "")
	return conflictFailure(cause)
}

// recordResolution logs a refused resolution. Resolution receipts are not
// stored: the log line is the record.
func (a *Authority) recordResolution(_ context.Context, receipt Receipt) {
	a.noteResolution(receipt)
	a.logReceipt(receipt)
}
