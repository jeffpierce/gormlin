// Package anthropic resolves exactly one credential reference,
// CREDREF-Q06-ANTHROPIC-SUBSCRIPTION-001, for account ACCT-Q06-ANTHROPIC-001
// on route class anthropic.subscription.messages. Its contract is
// provider-credential-reference-ownership.v1.md: it owns account-scoped
// resolution, serialized refresh, and a durable monotonic credential
// generation committed before the refreshed credential is used, and it emits
// only reference IDs, generations, and bounded outcomes — never material, in
// any log, error, receipt, or diagnostic. An OAuth failure on this selected
// subscription route is ERR-CREDENTIAL-UNAVAILABLE or ERR-AUTH-REJECTED and
// must never fall back to an ambient API key or to anthropic.api.messages,
// which is the reference implementation's behavior and explicitly not this
// contract's (provider-credential-reference-ownership.v1.md:33-35).
//
// Debug module name: seam.ModuleCredential. Implements
// seam.CredentialResolver, returning a handle that satisfies
// seam.HTTPCredentialHandle; open holds are
// HOLD-CREDENTIAL-ANTHROPIC-ISOLATION-001 and
// HOLD-CREDENTIAL-ANTHROPIC-DISTRIBUTION-001.
package anthropic
