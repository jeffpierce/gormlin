package codex

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const resumeRejectedCause = "thread_resume_rejected"

// resumeRefusedFailure carries Codex's own answer to a refused thread/resume
// (its JSON-RPC status and closed, text-free markers) from the managed
// transport to the continuation decision, which imports once.
func resumeRefusedFailure(status string, markers []string) *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseProvider,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: "Codex refused to resume the earlier thread.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.managed", Type: resumeRejectedCause,
			ProviderStatus: status, CauseChain: append([]string(nil), markers...)}}
}

// codexResumeRefusal reports Codex's own answer when thread/resume failed, as
// one log value ("rpc:<code> rejection:<class> ..."). answered is false when
// the failure is not Codex refusing: a lost reply, a closed process or a host
// failure before the request. Only Codex's answer makes the turn import.
func codexResumeRefusal(err error) (text string, answered bool) {
	if typed, ok := managedTypedFailure(err); ok && typed.UnderlyingCause.Type == resumeRejectedCause {
		return refusalText(typed.UnderlyingCause.ProviderStatus, typed.UnderlyingCause.CauseChain), true
	}
	if status, markers, ok := appserver.ResumeRejection(err); ok {
		return refusalText(status, markers), true
	}
	return "", false
}

func refusalText(status string, markers []string) string {
	return strings.TrimSpace(status + " " + strings.Join(markers, " "))
}
