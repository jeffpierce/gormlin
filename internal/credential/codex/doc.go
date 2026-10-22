// Package codex resolves exactly one credential reference,
// CREDREF-Q06-OPENAI-CODEX-001, for account ACCT-Q06-OPENAI-001 on route class
// openai.subscription.app-server. Its contract is
// provider-credential-reference-ownership.v1.md: the subscription predicate
// requires an account-scoped Codex profile with auth_mode chatgpt, an
// API-key-only profile does not satisfy it, and the resolved handle supplies
// child-process environment (CODEX_HOME) rather than an HTTP header. It emits
// only reference IDs, generations, and bounded outcomes; the auth.json body,
// its token fields, and any API-key pointer never enter a log, error, receipt,
// or diagnostic.
//
// Debug module name: seam.ModuleCredential. Implements
// seam.CredentialResolver, returning a handle that satisfies
// seam.ProcessCredentialHandle; open holds are HOLD-CREDENTIAL-OPENAI-AUTH-001
// and HOLD-CREDENTIAL-OPENAI-REFRESH-001, so an unresolved credential is a
// normal reportable state for this route today.
package codex
