package message

import "github.com/jeffpierce/gormlin/internal/seam"

// providerSnapshot is the dispatch dependency set selected at acceptance.
// Keeping these values on the job prevents later phases from independently
// choosing an adapter, resolver, or billing lane. The current host supplies
// static registries on the legacy path. Runtime-backed jobs instead carry an
// exact credential handle and a lease through settlement; their resolver returns
// only that captured handle and never reads a new profile during dispatch.
type providerSnapshot struct {
	nativeHome   seam.NativeHomeAffinity
	credential   seam.CredentialHandle
	releaseLease func()
	adapter      seam.ProviderAdapter
	resolver     seam.CredentialResolver
	metadata     seam.UsageBindingMetadata
	hasMetadata  bool
}

func (a *Authority) captureProvider(binding seam.BindingCoordinate) providerSnapshot {
	metadata, found := a.usageMetadata[binding.ModelBindingID]
	return providerSnapshot{adapter: a.adapters[binding.ModelBindingID],
		resolver: a.resolvers[binding.ModelBindingID], metadata: metadata, hasMetadata: found}
}
