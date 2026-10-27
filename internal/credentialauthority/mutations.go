package credentialauthority

import "context"

func (a *Authority) EnrollSource(ctx context.Context, request EnrollSourceRequest) (Receipt, error) {
	receipt, err := a.EnrollSourceTx(ctx, nil, request)
	if err != nil {
		return Receipt{}, err
	}
	a.logReceipt(receipt)
	return receipt, nil
}

func (a *Authority) RegisterReference(ctx context.Context, request RegisterReferenceRequest) (Receipt, error) {
	receipt, err := a.RegisterReferenceTx(ctx, nil, request)
	if err != nil {
		return Receipt{}, err
	}
	a.logReceipt(receipt)
	return receipt, nil
}

func (a *Authority) Invalidate(ctx context.Context, request InvalidateRequest) (Receipt, error) {
	receipt, err := a.InvalidateTx(ctx, nil, request)
	if err != nil {
		return Receipt{}, err
	}
	a.logReceipt(receipt)
	return receipt, nil
}

func (a *Authority) ReplaceSource(ctx context.Context, request ReplaceSourceRequest) (Receipt, error) {
	receipt, err := a.ReplaceSourceTx(ctx, nil, request)
	if err != nil {
		return Receipt{}, err
	}
	a.logReceipt(receipt)
	return receipt, nil
}
