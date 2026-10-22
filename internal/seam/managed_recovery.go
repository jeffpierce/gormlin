package seam

import "context"

// ManagedRecoveryProvider owns all retained-attempt provider operations.
// Resolution is inert; each operation owns its process and cleanup.
type ManagedRecoveryProvider interface {
	ProviderRecoveryInspector
	ProviderCompletedReader
	ProviderRecoveryStopper
}

type ManagedRecoveryResolution struct {
	Credential CredentialHandle
	Provider   ManagedRecoveryProvider
}

type ManagedRecoveryResolver interface {
	ResolveRecovery(context.Context, SavedProviderAttempt) (ManagedRecoveryResolution, error)
}
