// Package message is MessageAuthority: it mints operation_id, trace_id,
// command_id, and causal_id, validates the standing agent, conversation head,
// message generation, exact binding, vendor model, and execution mode, and
// only then emits gormlin.message.accepted.v1 or a typed
// gormlin.message.error.v1 (operation-envelope.v1.md:39-50). Its contract is
// that no dispatch happens without every coordinate resolved — a binding whose
// vendor_model_id is a hold returns ERR-MODEL-SELECTION-HOLD before transport,
// never a substituted model — and that the terminal result, the new
// conversation head, and the durable receipt commit as one unit, with the
// operation's own config_revision recorded rather than the current one. It
// drives the provider adapter, routes every event through the stream sink, and
// hands every failure to the classifier instead of typing one itself.
//
// Debug module name: seam.ModuleMessage. Consumes seam.ProviderAdapter,
// seam.MessageStore, seam.OutcomeClassifier, and seam.CredentialResolver;
// implements seam.StreamSink for the events it fans out to the shell.
package message
