package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// The code-to-refusal table for the 2026-09-21 refusal-cause amendment of
// the bridge wire contract. A bridge error reply carries an
// additive optional cause_type so a frontend can render a refusal as one
// glyph+word instead of parsing the message.
//
// Two rules hold this table honest:
//
//   - A row exists only where the code by itself says which refusal happened.
//     ERR-ROUTE-UNAVAILABLE and ERR-PROTOCOL-UNQUALIFIED are each produced at
//     many bridge boundaries and mean several different things, so they have no
//     row: the field is omitted and the consumer falls back to the code. The
//     producer that knows the refusal supplies it instead, through
//     replyTypedError or replyErrorCause, and that value wins.
//   - Every value is copied from seam's closed vocabulary. Nothing here is
//     composed, and seam drops an unregistered value at the wire boundary.
var refusalByCode = map[seam.Code]seam.RefusalCause{
	// Request shape and registration.
	seam.CodeBridgeUnknownSchema: seam.RefusalUnknownSchema,

	// Admission and capacity.
	seam.CodeAdmissionQueueFull:    seam.RefusalQueueFull,
	seam.CodeJobCapacity:           seam.RefusalQueueFull,
	seam.CodeRequestLimit:          seam.RefusalQueueFull,
	seam.CodeDispatchJournalFailed: seam.RefusalDependencyUnavailable,
	seam.CodeConversationBusy:      seam.RefusalBusy,

	// Identity and ordering. A stale caller generation and a lost commit race
	// are distinct refusals and stay distinct here.
	seam.CodeGenerationStale:    seam.RefusalGenerationStale,
	seam.CodeConfigStale:        seam.RefusalGenerationStale,
	seam.CodeCatalogStale:       seam.RefusalGenerationStale,
	seam.CodeAttachmentStale:    seam.RefusalGenerationStale,
	seam.CodeStandingRouteStale: seam.RefusalGenerationStale,
	seam.CodeNativeCatalogStale: seam.RefusalGenerationStale,
	seam.CodePresenceLeaseStale: seam.RefusalGenerationStale,
	seam.CodeJobStale:           seam.RefusalGenerationStale,

	seam.CodeCommitConflict:             seam.RefusalRevisionConflict,
	seam.CodeJobConflict:                seam.RefusalRevisionConflict,
	seam.CodeDAGConflict:                seam.RefusalRevisionConflict,
	seam.CodeConversationActionConflict: seam.RefusalRevisionConflict,

	// Targets that do not resolve.
	seam.CodeBindingMissing:      seam.RefusalTargetNotFound,
	seam.CodeConversationMissing: seam.RefusalTargetNotFound,
	seam.CodeJobMissing:          seam.RefusalTargetNotFound,

	// Credential, policy, and the far side.
	seam.CodeCredentialUnavailable:  seam.RefusalCredentialUnavailable,
	seam.CodeAuthRejected:           seam.RefusalAuthRejected,
	seam.CodeCredentialWrongLane:    seam.RefusalPolicyHold,
	seam.CodeDistributionRestricted: seam.RefusalPolicyHold,
	seam.CodeModelSelectionHold:     seam.RefusalPolicyHold,
	seam.CodeFallbackNotAllowed:     seam.RefusalPolicyHold,
	seam.CodeJobDenied:              seam.RefusalPolicyHold,
	seam.CodeAgentDisabled:          seam.RefusalPolicyHold,
	seam.CodeDAGHeld:                seam.RefusalPolicyHold,
	seam.CodeGoalTagUnconfirmed:     seam.RefusalPolicyHold,
	seam.CodeGoalNotActive:          seam.RefusalPolicyHold,
	seam.CodeOrphanHeld:             seam.RefusalPolicyHold,
	seam.CodeRateLimited:            seam.RefusalRateLimited,

	// Lifetime.
	seam.CodeCancelled: seam.RefusalCancelled,

	// Host-side availability of one named capability.
	seam.CodeNativeCatalogUnavailable: seam.RefusalCapabilityNotWired,
	seam.CodePolicyUnavailable:        seam.RefusalDependencyUnavailable,
	seam.CodeAgentUnavailable:         seam.RefusalDependencyUnavailable,
}

// refusalForCode returns the refusal this code alone establishes, or
// RefusalUnclassified when it establishes none. It never guesses: an
// unclassified reply is a smaller claim than a wrong one.
//
// Deliberately absent, because one code covers several refusals there:
// ERR-ROUTE-UNAVAILABLE, ERR-PROTOCOL-UNQUALIFIED, ERR-CONFIG-COMMAND-CONFLICT,
// ERR-PROVIDER-REJECTED,
// ERR-BINDING-AMBIGUOUS, ERR-CONFIG-INVALID, ERR-DAG-INVALID, ERR-JOB-INVALID,
// ERR-STREAM-TERMINAL-LOST, ERR-UNSAFE-RETRY, ERR-PRESENCE-REGISTRATION.
//
// ERR-DAG-CREATE-UNCONFIRMED is also absent, and on purpose: it is not a policy hold. A create whose write could not be
// confirmed is sent again with the same command id, which the host dedupes, so nothing waits on the person.
func refusalForCode(code seam.Code) seam.RefusalCause {
	return refusalByCode[code].Wire()
}

// stateRefusals are the causes a correct host returns to a well-formed request
// because of the current state: busy, stale, conflicting, missing, held by
// policy, refused by the far side, cancelled or closing. replyErrorCause logs
// them as receipts rather than warnings; a warning means a host or page fault.
var stateRefusals = map[seam.RefusalCause]bool{
	seam.RefusalBusy: true, seam.RefusalQueueFull: true, seam.RefusalHostClosed: true, seam.RefusalStartupIncomplete: true,
	seam.RefusalGenerationStale: true, seam.RefusalRevisionConflict: true, seam.RefusalTargetNotFound: true,
	seam.RefusalCredentialUnavailable: true, seam.RefusalAuthRejected: true, seam.RefusalPolicyHold: true,
	seam.RefusalProviderUnavailable: true, seam.RefusalRateLimited: true, seam.RefusalContentRefused: true,
	seam.RefusalCancelled: true,
}
