// Package anthropic dispatches the first capability's binding,
// PMB-Q06-FIRST-ANTHROPIC-001, over route type
// RT-ANTHROPIC-SUBSCRIPTION-MESSAGES: direct HTTP POST /v1/messages with
// Content-Type application/json and anthropic-version 2023-06-01, in ordinary
// execution mode, with SSE when the command asks for a stream
// (wire-contract.v1.md:177-190). Its contract is that the request body
// preserves model, max_tokens, messages, system blocks, tools, and stream as
// distinct fields; that a 200 response carrying an SSE error event is not
// reported as completed, because terminal framing is required; and that the
// selected subscription route rejects an API-key payer substitution rather
// than silently becoming anthropic.api.messages or the CLI route. It never
// mints a conversation identity or chooses a payer. Where Anthropic documents
// the cause of a failure (a 400/402/409/413 type, a refusal or max_tokens
// stop, an error event, a send that never left the machine) it names it on
// DispatchOutcome.Failure; every other failure stays evidence for the host
// classifier. Replays happen only after a pre-generation 400 with a documented
// fix (adapter_send.go).
//
// Debug module name: seam.ModuleProviderAnthropic. Implements
// seam.ProviderAdapter; consumes seam.HTTPCredentialHandle and emits through
// seam.StreamSink. HOLD-ANTHROPIC-DISTRIBUTION-001 and
// HOLD-ANTHROPIC-ACTIVATION-001 are open against this route.
package anthropic
