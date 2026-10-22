package seam

import "time"

// DiagnosticSnapshot is the state the diagnostic lane answers with. It is
// assembled by internal/diag from host-owned state only: a diagnostic must be
// answerable without a round trip through a wedged executor
// (browser-host-admission.v1.md:110-114, rule A3).
//
// This is the "troubleshooting without source archaeology" surface of
// CLAUDE.md: everything an operator needs to explain a stuck or misrouted
// operation, with no secret and no arbitrary body in any field.
type DiagnosticSnapshot struct {
	CapturedAt time.Time `json:"captured_at"`
	// QueueDepths is the observed depth and configured bound per admission
	// lane, read at capture time rather than predicted.
	QueueDepths map[AdmissionLane]QueueDepth `json:"queue_depths"`
	// LastOperation is the most recent operation the host observed, or null
	// when none has run since start.
	LastOperation *OperationSummary `json:"last_operation"`
	// Ledger is the open ledger's identity, or null when the ledger is not
	// open.
	Ledger *LedgerIdentity `json:"ledger"`
	// ConfigRevision is the revision currently live in the configuration
	// authority.
	ConfigRevision ConfigRevision `json:"config_revision"`
	// EnabledDebugModules is the live --debug selection, which is
	// live-configurable without a restart (CLAUDE.md).
	EnabledDebugModules []ModuleName `json:"enabled_debug_modules"`
	// **[Amended 2026-09-24: J3 §7]** CodexBinary is the resolved codex
	// executable for the fast-follow route. An unresolved binary is a normal,
	// reportable state rather than an error to hide.
	CodexBinary CodexBinaryInfo `json:"codex_binary"`
	// CredentialResolvers is the last outcome per registered resolver:
	// references and generations only, never material.
	CredentialResolvers []CredentialResolverOutcome `json:"credential_resolvers"`
}

// OperationSummary is the bounded description of one operation the host
// observed. It carries coordinates and classification, never content.
type OperationSummary struct {
	OperationID OpaqueID `json:"operation_id"`
	TraceID     OpaqueID `json:"trace_id"`
	CommandID   OpaqueID `json:"command_id"`
	// Binding is the coordinate in play, or null if routing never resolved
	// one.
	Binding *BindingCoordinate `json:"binding"`
	// Outcome is empty while the operation is still in flight.
	Outcome    Outcome    `json:"outcome"`
	StartedAt  time.Time  `json:"started_at"`
	TerminalAt *time.Time `json:"terminal_at"`
	// LastStreamSequence is the highest sequence observed, or null when no
	// stream event was emitted.
	LastStreamSequence *int64 `json:"last_stream_sequence"`
	// ErrorCode is the typed code when the operation ended non-completed.
	ErrorCode Code `json:"error_code,omitempty"`
}

// CodexBinaryInfo reports the resolved codex executable and the version it
// self-reported.
type CodexBinaryInfo struct {
	Resolved bool   `json:"resolved"`
	Path     string `json:"path,omitempty"`
	Version  string `json:"version,omitempty"`
	// Error is the bounded reason resolution failed, e.g. not found on PATH.
	Error string `json:"error,omitempty"`
}

// CredentialResolverOutcome is one resolver's last observed outcome. The field
// set is the emission list of
// provider-credential-reference-ownership.v1.md:44-51: reference, ownership
// coordinate, generation, resolver revision, effective auth class,
// timestamps, outcome, and bounded evidence. No field carries material.
type CredentialResolverOutcome struct {
	CredentialReferenceID CredentialReferenceID `json:"credential_reference_id"`
	AccountID             OpaqueID              `json:"account_id"`
	RouteTypeID           OpaqueID              `json:"route_type_id"`
	CredentialGeneration  *int64                `json:"credential_generation"`
	ResolverRevision      string                `json:"resolver_revision"`
	EffectiveAuthClass    AuthClass             `json:"effective_auth_class"`
	ResolvedAt            *time.Time            `json:"resolved_at"`
	ExpiresAt             *time.Time            `json:"expires_at"`
	Outcome               CredentialOutcome     `json:"outcome"`
	Evidence              []Evidence            `json:"evidence"`
}

// ## Amendment record (2026-09-24)
// - Replaced internal/seam/diagnostics.go:30-32:
//   // CodexBinary is the resolved codex executable for the fast-follow route.
//   // HOLD-OPENAI-BINARY-001 is open, so an unresolved binary is a normal,
//   // reportable state rather than an error to hide.
