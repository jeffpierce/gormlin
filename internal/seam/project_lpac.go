package seam

// WindowsLPACLaunch carries the host's per-launch package identity and receipt.
// The launcher must prove LPAC and this package SID before resuming the child.
type WindowsLPACLaunch struct {
	PackageSID    string
	ReadRoots     []string
	WriteRoots    []string
	DeniedClasses []string
	Agent         OpaqueID
	OperationID   OpaqueID
	ToolCallID    string
}

const (
	CodeProjectReadBoundaryUnavailable Code = "ERR-TOOL-PROJECT-READ-BOUNDARY-UNAVAILABLE"
	CauseWindowsProjectReadUnavailable      = "windows_project_read_backend_unavailable"
)

func WindowsProjectReadUnavailable(cause string) TypedError {
	return TypedError{
		Code: CodeProjectReadBoundaryUnavailable, Phase: PhaseValidation,
		Retryability: RetryNever, Fallback: FallbackNever,
		Resumption: ResumptionNone, Presentation: PresentationPolicyHold,
		Message: "Windows Project exec could not establish the filesystem read boundary. " + cause,
		UnderlyingCause: UnderlyingCause{
			Source: "tool.exec", Type: CauseWindowsProjectReadUnavailable, Message: cause,
		},
	}
}
