package credentialauthority

import "context"

func (a *Authority) EnrollSource(ctx context.Context, request EnrollSourceRequest) (Receipt, error) {
	tx, err := a.beginWrite(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, err := a.EnrollSourceTx(ctx, tx, request)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return Receipt{}, storageFailure("enroll_source_commit")
	}
	a.logReceipt(receipt)
	return receipt, nil
}

func (a *Authority) RegisterReference(ctx context.Context, request RegisterReferenceRequest) (Receipt, error) {
	tx, err := a.beginWrite(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, err := a.RegisterReferenceTx(ctx, tx, request)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return Receipt{}, storageFailure("register_reference_commit")
	}
	a.logReceipt(receipt)
	return receipt, nil
}

func (a *Authority) Invalidate(ctx context.Context, request InvalidateRequest) (Receipt, error) {
	tx, err := a.beginWrite(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, err := a.InvalidateTx(ctx, tx, request)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return Receipt{}, storageFailure("invalidate_commit")
	}
	a.logReceipt(receipt)
	return receipt, nil
}

func (a *Authority) ReplaceSource(ctx context.Context, request ReplaceSourceRequest) (Receipt, error) {
	tx, err := a.beginWrite(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, err := a.ReplaceSourceTx(ctx, tx, request)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return Receipt{}, storageFailure("replace_source_commit")
	}
	a.logReceipt(receipt)
	return receipt, nil
}
