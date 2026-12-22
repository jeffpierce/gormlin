package seam

const (
	CodeProjectReadBoundaryUnavailable Code = "ERR-TOOL-PROJECT-READ-BOUNDARY-UNAVAILABLE"
	CauseProjectReadUnavailable             = "project_read_backend_unavailable"
)

// ProjectReadUnavailable refuses a Project command whose read boundary could
// not be put in place. Nothing ran, and no weaker boundary is tried.
func ProjectReadUnavailable(cause string) TypedError {
	return TypedError{
		Code: CodeProjectReadBoundaryUnavailable, Phase: PhaseValidation,
		Retryability: RetryNever, Fallback: FallbackNever,
		Resumption: ResumptionNone, Presentation: PresentationPolicyHold,
		Message: "This Project-mode command did not start: its read boundary could not be set up. " + cause,
		UnderlyingCause: UnderlyingCause{
			Source: "tool.exec", Type: CauseProjectReadUnavailable, Message: cause,
		},
	}
}
