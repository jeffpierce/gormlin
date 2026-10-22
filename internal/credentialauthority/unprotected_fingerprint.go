package credentialauthority

import "context"

// UnprotectedFingerprintProvider keeps the legacy credential-generation wire
// working without a private key, platform store, or startup recovery gate.
type UnprotectedFingerprintProvider struct{}

func (UnprotectedFingerprintProvider) Current(context.Context) (FingerprintKey, error) {
	return FingerprintKey{
		ID:     "unprotected-v1",
		Secret: []byte("gormlin-pre-polish-public-fingerprint-value"),
	}, nil
}

func (p UnprotectedFingerprintProvider) Previous(ctx context.Context, id string) (FingerprintKey, bool, error) {
	key, _ := p.Current(ctx)
	return key, id == key.ID, nil
}
