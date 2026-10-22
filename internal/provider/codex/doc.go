// Package codex dispatches the fast-follow binding,
// PMB-Q06-FASTFOLLOW-OPENAI-001, over route type
// RT-OPENAI-SUBSCRIPTION-APPSERVER: a `codex app-server` child process
// speaking one JSON object per line over stdin/stdout, in native_agent
// execution mode (wire-contract.v1.md:192-205). Its contract is the app-server
// lifecycle — initialize once, then the initialized notification, then
// thread/start or thread/resume, then turn/start with the explicit threadId,
// input, and model — plus two rules that keep identity straight: the
// thread/turn IDs are seam.ProviderSession data and never conversation_id, and
// a server request for approval or auth is a protocol event that must not be
// silently answered with an unrelated account. The pinned reference omits a
// jsonrpc field and the installed schema is unproven, so protocol mismatch is
// ERR-PROTOCOL-UNQUALIFIED, never a guess or an openai.api.http substitution.
//
// **[Amended 2026-09-24: J3 §7]** Debug module name: seam.ModuleProviderCodex.
// Implements seam.ProviderAdapter; consumes seam.ProcessCredentialHandle and
// emits through seam.StreamSink.
//
// ## Amendment record (2026-09-24)
//   - Replaced internal/provider/codex/doc.go:15-18:
//     Debug module name: seam.ModuleProviderCodex. Implements
//     seam.ProviderAdapter; consumes seam.ProcessCredentialHandle and emits
//     through seam.StreamSink. HOLD-OPENAI-BINARY-001 and HOLD-OPENAI-AUTH-001 are
//     open against this route.
package codex
