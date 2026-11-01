package seam

// The closed refusal vocabulary of wire-contract.v1.md's "Refusal cause
// vocabulary" amendment (2026-09-21).
//
// One stable Code covers many distinct refusals: CodeRouteUnavailable and
// CodeProtocolUnqualified are each produced at many bridge boundaries, so a
// frontend that wants one glyph+word for a refusal would otherwise have to
// parse TypedError.Message. RefusalCause is that classification, carried
// additively beside the code.
//
// It is a classification, never evidence and never free text: a value is copied
// from this set or the field is omitted. No provider message, exception string,
// path, credential, or transcript fragment may reach it. Adding a value is an
// amendment to the contract's table, not a local choice.
//
// The host's typed refusal vocabulary (UnderlyingCause.Type) maps into this
// set. The producer of the typed error owns that mapping; this file owns only
// the vocabulary.
type RefusalCause string

const (
	// RefusalUnclassified is the zero value: the producer could not classify
	// this refusal. It serializes as an absent field, and a consumer falls
	// back to the Code.
	RefusalUnclassified RefusalCause = ""

	// Shape of the request itself.
	RefusalMalformedRequest   RefusalCause = "malformed-request"
	RefusalRequestTooLarge    RefusalCause = "request-too-large"
	RefusalUnknownSchema      RefusalCause = "unknown-schema"
	RefusalUnknownAction      RefusalCause = "unknown-action"
	RefusalMissingCoordinates RefusalCause = "missing-coordinates"

	// Availability of the host side of the seam.
	RefusalCapabilityNotWired    RefusalCause = "capability-not-wired"
	RefusalStartupIncomplete     RefusalCause = "startup-incomplete"
	RefusalHostClosed            RefusalCause = "host-closed"
	RefusalDependencyUnavailable RefusalCause = "dependency-unavailable"
	RefusalBusy                  RefusalCause = "busy"
	RefusalQueueFull             RefusalCause = "queue-full"

	// Identity and ordering.
	RefusalGenerationStale  RefusalCause = "generation-stale"
	RefusalRevisionConflict RefusalCause = "revision-conflict"
	RefusalTargetNotFound   RefusalCause = "target-not-found"

	// Credential, policy, and the far side.
	RefusalCredentialUnavailable RefusalCause = "credential-unavailable"
	RefusalAuthRejected          RefusalCause = "auth-rejected"
	RefusalPolicyHold            RefusalCause = "policy-hold"
	RefusalProviderUnavailable   RefusalCause = "provider-unavailable"
	RefusalRateLimited           RefusalCause = "rate-limited"
	// RefusalContentRefused: the host or the far side read what the operator
	// supplied and refused it for what it contains (a folder that is not an
	// extension, a manifest Chrome rejects).
	RefusalContentRefused RefusalCause = "content-refused"

	// Lifetime of this operation.
	RefusalCancelled        RefusalCause = "cancelled"
	RefusalDeadlineExceeded RefusalCause = "deadline-exceeded"

	// Observation, and the classified last resort.
	RefusalObservationUnavailable RefusalCause = "observation-unavailable"
	RefusalInternalError          RefusalCause = "internal-error"
)

// refusalCauses is the contract table in its documented order.
var refusalCauses = []RefusalCause{
	RefusalMalformedRequest, RefusalRequestTooLarge, RefusalUnknownSchema,
	RefusalUnknownAction, RefusalMissingCoordinates,
	RefusalCapabilityNotWired, RefusalStartupIncomplete, RefusalHostClosed,
	RefusalDependencyUnavailable, RefusalBusy, RefusalQueueFull,
	RefusalGenerationStale, RefusalRevisionConflict, RefusalTargetNotFound,
	RefusalCredentialUnavailable, RefusalAuthRejected, RefusalPolicyHold,
	RefusalProviderUnavailable, RefusalRateLimited, RefusalContentRefused,
	RefusalCancelled, RefusalDeadlineExceeded,
	RefusalObservationUnavailable, RefusalInternalError,
}

var refusalCauseIndex = func() map[RefusalCause]struct{} {
	m := make(map[RefusalCause]struct{}, len(refusalCauses))
	for _, c := range refusalCauses {
		m[c] = struct{}{}
	}
	return m
}()

// Valid reports whether c is a registered value. The empty RefusalUnclassified
// is not valid to send: a producer omits the field instead.
func (c RefusalCause) Valid() bool {
	_, ok := refusalCauseIndex[c]
	return ok
}

// Wire returns c when it is registered and RefusalUnclassified otherwise, so an
// unregistered value is dropped from a reply rather than leaving the seam as
// free text.
func (c RefusalCause) Wire() RefusalCause {
	if c.Valid() {
		return c
	}
	return RefusalUnclassified
}
