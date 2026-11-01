package seam

// The contract's stable-code table as data, split from errors.go so each file
// stays within the project's 300-line limit. Wire shape is unchanged.

// CodeStatus separates frozen contract codes from F01's amendment proposals so
// a consumer can tell which is which without reading this file.
type CodeStatus string

const (
	CodeStatusStable            CodeStatus = "stable"
	CodeStatusAmendmentProposal CodeStatus = "f01-amendment-proposal"
)

// CodeDefault is one row of the wire contract's stable-code table as data.
//
// The table gives a Meaning and a "Default classification" of
// retryability / presentation. It does NOT assign a phase per code. Phase is
// therefore filled only where a contract names one, cited on the row, and left
// PhaseUnspecified everywhere else rather than invented here; the classifier
// owns that assignment from the actual cause.
type CodeDefault struct {
	Code         Code
	Status       CodeStatus
	Phase        Phase
	Retryability Retryability
	Presentation Presentation
	// DependsOnCause marks a row whose classification the contract explicitly
	// defers to the cause instead of fixing.
	DependsOnCause bool
	Meaning        string
}

// codeDefaults is the table in wire-contract.v1.md:155-171 order, followed by
// the two F01 amendment proposals.
var codeDefaults = []CodeDefault{
	{Code: CodeBindingMissing, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationUserAction,
		Meaning: "Binding ID does not resolve."},
	{Code: CodeBindingAmbiguous, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationUserAction,
		Meaning: "More than one account/route/model matches."},
	// Phase per census/Q06/first-capability-witness-plan.v1.md:325.
	{Code: CodeModelSelectionHold, Status: CodeStatusStable, Phase: PhaseValidation, Retryability: RetryNever, Presentation: PresentationPolicyHold,
		Meaning: "Binding lacks an explicit vendor model."},
	{Code: CodeGenerationStale, Status: CodeStatusStable, Retryability: RetryReconcileFirst, Presentation: PresentationUserAction,
		Meaning: "Caller head or message generation is stale."},
	// Phase per census/Q06/first-capability-witness-plan.v1.md:90 and :258.
	{Code: CodeCredentialUnavailable, Status: CodeStatusStable, Phase: PhaseCredential, Retryability: RetryExplicitPolicyOnly, Presentation: PresentationOperatorAttention,
		Meaning: "Selected credential reference cannot be resolved."},
	{Code: CodeCredentialWrongLane, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationOperatorAttention,
		Meaning: "Credential evidence belongs to another payer or route class."},
	// Phase per census/Q06/first-capability-witness-plan.v1.md:259.
	{Code: CodeAuthRejected, Status: CodeStatusStable, Phase: PhaseProvider, Retryability: RetryExplicitPolicyOnly, Presentation: PresentationOperatorAttention,
		Meaning: "Selected route rejected authentication."},
	{Code: CodeDistributionRestricted, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationPolicyHold,
		Meaning: "Policy/distribution qualification is unresolved or rejects the route."},
	// Phase per census/Q06/first-capability-witness-plan.v1.md:124.
	{Code: CodeRouteUnavailable, Status: CodeStatusStable, Phase: PhaseTransport, Retryability: RetryExplicitPolicyOnly, Presentation: PresentationTransient,
		Meaning: "Selected transport is unavailable."},
	{Code: CodeProtocolUnqualified, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationPolicyHold,
		Meaning: "Protocol/version required by the selected route is not proven."},
	// "depends on cause; preserve status" (wire-contract.v1.md:165): the
	// contract fixes no default, so none is invented. The classifier must
	// resolve both fields from the preserved provider status.
	{Code: CodeProviderRejected, Status: CodeStatusStable, Retryability: RetryCauseDependent, Presentation: PresentationUnspecified, DependsOnCause: true,
		Meaning: "Provider returned a non-auth failure."},
	{Code: CodeRateLimited, Status: CodeStatusStable, Retryability: RetrySafeAfterBackoff, Presentation: PresentationTransient,
		Meaning: "Provider rate limit."},
	{Code: CodeStreamTerminalLost, Status: CodeStatusStable, Retryability: RetryReconcileFirst, Presentation: PresentationOperatorAttention,
		Meaning: "Stream ended without a terminal event."},
	{Code: CodeCancelled, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationUserAction,
		Meaning: "Explicit cancellation."},
	{Code: CodeUnsafeRetry, Status: CodeStatusStable, Retryability: RetryReconcileFirst, Presentation: PresentationOperatorAttention,
		Meaning: "Outcome may have committed remotely and cannot be replayed blindly."},
	{Code: CodeFallbackNotAllowed, Status: CodeStatusStable, Retryability: RetryNever, Presentation: PresentationPolicyHold,
		Meaning: "A caller attempted an unregistered fallback edge."},
	{Code: CodeCommitConflict, Status: CodeStatusStable, Retryability: RetryReconcileFirst, Presentation: PresentationTransient,
		Meaning: "Local conversation head commit lost a generation race."},

	{Code: CodeAdmissionQueueFull, Status: CodeStatusAmendmentProposal, Phase: PhaseValidation, Retryability: RetrySafeAfterBackoff, Presentation: PresentationTransient,
		Meaning: "A named admission lane's bounded queue is at capacity."},
	{Code: CodeDispatchJournalFailed, Status: CodeStatusAmendmentProposal, Phase: PhaseCommit, Retryability: RetryReconcileFirst, Presentation: PresentationOperatorAttention,
		Meaning: "The dispatch journal could not record the admission or the dispatch-started marker."},
	{Code: CodeBridgeUnknownSchema, Status: CodeStatusAmendmentProposal, Phase: PhaseValidation, Retryability: RetryNever, Presentation: PresentationPolicyHold,
		Meaning: "Inbound bridge message schema_version is not registered for its kind."},
	{Code: CodeContextSummaryFailed, Status: CodeStatusAmendmentProposal, Phase: PhaseValidation, Retryability: RetryReconcileFirst, Presentation: PresentationOperatorAttention,
		Meaning: "The selected route could not produce a complete bounded context summary."},
	contextOverflowCodeDefault,
}

var codeIndex = func() map[Code]CodeDefault {
	m := make(map[Code]CodeDefault, len(codeDefaults))
	for _, d := range codeDefaults {
		m[d.Code] = d
	}
	return m
}()

// DefaultsFor returns the contract row for code. The second result is false
// for an unregistered code; callers must not synthesize a classification for
// one.
func DefaultsFor(code Code) (CodeDefault, bool) {
	d, ok := codeIndex[code]
	return d, ok
}

// AllCodeDefaults returns every row, stable codes first, in contract order.
func AllCodeDefaults() []CodeDefault {
	out := make([]CodeDefault, len(codeDefaults))
	copy(out, codeDefaults)
	return out
}

// StableCodes returns the seventeen codes frozen by wire-contract.v1.md.
func StableCodes() []Code { return codesWithStatus(CodeStatusStable) }

// AmendmentProposalCodes returns the codes F01 proposes as an amendment.
func AmendmentProposalCodes() []Code { return codesWithStatus(CodeStatusAmendmentProposal) }

func codesWithStatus(s CodeStatus) []Code {
	out := make([]Code, 0, len(codeDefaults))
	for _, d := range codeDefaults {
		if d.Status == s {
			out = append(out, d.Code)
		}
	}
	return out
}
