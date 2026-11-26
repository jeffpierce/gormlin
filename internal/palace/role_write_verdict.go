package palace

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// roleWriterVerdict is the role guard's decision about one writer. cause is a
// bounded label for the log; provenanceCause is the host's own reason when the
// tool path found the writer to be delegated work.
type roleWriterVerdict struct {
	allowed         bool
	cause           string
	provenanceCause string
}

// Causes the guard reports. Only the first three allow.
const (
	causeFaceServesPrime   = "face_serves_prime"
	causePrimeProvenance   = "authorized_prime_provenance"
	causeAgentProvenance   = "authorized_agent_provenance"
	causeOperatorRoute     = "operator_route"
	causeFaceNotPrime      = "only_prime_may_write_roles"
	causeNotPrime          = "only_prime_may_write_roles"
	causeDelegatedWork     = "delegated_work_may_not_write_roles"
	causeProvenanceMissing = "prime_provenance_missing"
)

// roleWriterVerdictFor decides whether the writer may change role-defining
// state.
//
// A tool face qualifies only when it serves the Prime role: its stamp carries
// the face's configured role in FaceRole, and the operator who configured the
// face and enabled its tool family chose to let Prime's tools be called from
// outside (project lead, gormlin:158, 2026-11-22). A face serving any other
// role is refused. Its principal stays face:<id>, so receipts and labels still
// say it was a face.
//
// A writer whose principal is Prime counts as Prime only by provenance. The
// Palace tool stamps the host's verdict (tools.PrimeMutationAuthority) into
// Provenance and Refusal, and a DAG task or spawned agent may run as
// agent:prime:main, so the principal alone proves nothing: a work origin, a
// refusal, or no verdict at all is refused (gormlin_bugs:258).
func roleWriterVerdictFor(writer seam.WriterStamp) roleWriterVerdict {
	if writer.Kind == seam.WriterKindToolFace {
		if writer.FaceRole == string(seam.StandingAgentID) {
			return roleWriterVerdict{allowed: true, cause: causeFaceServesPrime}
		}
		return roleWriterVerdict{cause: causeFaceNotPrime, provenanceCause: "face_role_is_not_prime"}
	}
	if writer.Principal == string(seam.StandingAgentID) {
		switch {
		case writer.Refusal != "":
			return roleWriterVerdict{cause: causeDelegatedWork, provenanceCause: writer.Refusal}
		case writer.Kind == seam.WriterKindWork:
			return roleWriterVerdict{cause: causeDelegatedWork, provenanceCause: "work_origin"}
		case writer.Provenance == "":
			return roleWriterVerdict{cause: causeProvenanceMissing, provenanceCause: "no_host_verdict_on_stamp"}
		}
		return roleWriterVerdict{allowed: true, cause: causePrimeProvenance}
	}
	if writer.Principal != "" {
		switch {
		case writer.Refusal == seam.StandingAgentLacksFullAuthority:
			return roleWriterVerdict{cause: seam.StandingAgentLacksFullAuthority, provenanceCause: writer.Refusal}
		case writer.Kind == seam.WriterKindWork || writer.Refusal == "delegated_work":
			return roleWriterVerdict{cause: causeDelegatedWork, provenanceCause: writer.Refusal}
		case writer.Refusal != "":
			return roleWriterVerdict{cause: causeProvenanceMissing, provenanceCause: writer.Refusal}
		case writer.Kind == seam.WriterKindLocalGUI && (writer.Provenance == seam.PrimaryAgentTurnProvenance || writer.Provenance == seam.AgentWakeProvenance):
			return roleWriterVerdict{allowed: true, cause: causeAgentProvenance}
		}
		return roleWriterVerdict{cause: causeNotPrime}
	}
	if writer.Kind == seam.WriterKindMemoryBankGUI || writer.Kind == seam.WriterKindHostAPI {
		return roleWriterVerdict{allowed: true, cause: causeOperatorRoute}
	}
	return roleWriterVerdict{cause: causeNotPrime}
}

// logRoleWrite receipts one role-defining write decision. Operator routes and
// provenance-less allows stay quiet as before; faces, Prime tool calls and
// every refusal are logged with provenance, caller and ids.
func (s *Store) logRoleWrite(v roleWriterVerdict, writer seam.WriterStamp, database string, after Memory, what string) {
	if s == nil || s.log == nil || (v.allowed && v.cause == causeOperatorRoute) {
		return
	}
	attrs := []any{"receipt", true, "module", "palace", "decision_point", "role_write_guard",
		"database", database, "memory_id", after.ID, "memory_type", after.MemoryType, "change", what,
		"writer_kind", writer.Kind, "caller", receiptPrincipal(writer), "standing_agent_id", roleWriterAgentID(writer), "provenance", writer.Provenance,
		"provenance_cause", v.provenanceCause, "face_role", writer.FaceRole, "operation_id", writer.OperationID, "cause", v.cause}
	switch {
	case v.allowed && writer.Kind == seam.WriterKindToolFace:
		s.log.Info("palace agents write allowed for tool face", append(attrs, "outcome", "allowed", "decision", "allowed",
			"face_id", strings.TrimPrefix(writer.Principal, "face:"))...)
	case v.allowed:
		s.log.Info("palace agents write allowed", append(attrs, "outcome", "allowed", "decision", "allowed")...)
	default:
		s.log.Info("palace agents write refused", append(attrs, "outcome", "refused", "decision", "refused")...)
	}
}

func roleWriterAgentID(writer seam.WriterStamp) string {
	if writer.Kind == seam.WriterKindToolFace {
		return writer.FaceRole
	}
	return writer.Principal
}

// refusal is the typed, plain-words error for a refused role write.
func (v roleWriterVerdict) refusal(what string) error {
	message := fmt.Sprintf("%s: only Prime or an agent with full authority can %s from its own conversation. Please ask Prime to make the change. %s",
		seam.CodeRoleWriteDenied, what, seam.StandingAgentFullAuthorityHelp)
	if v.cause == causeFaceNotPrime && v.provenanceCause == "face_role_is_not_prime" {
		message = fmt.Sprintf("%s: a tool face must serve Prime to %s. Please ask Prime to make the change.", seam.CodeRoleWriteDenied, what)
	}
	if v.cause == causeProvenanceMissing {
		message = fmt.Sprintf("%s: this write did not come with proof of an authorized primary conversation, so it cannot %s. "+
			"This write was refused; ask Prime to make the change in a primary conversation.", seam.CodeRoleWriteDenied, what)
	}
	if v.cause == causeDelegatedWork {
		message = fmt.Sprintf("%s: delegated work (a DAG task, spawned agent or delegated goal) cannot %s, even when it runs as Prime. "+
			"This write was refused; ask Prime to make the change in a primary conversation.", seam.CodeRoleWriteDenied, what)
	}
	return seam.TypedError{Code: seam.CodeRoleWriteDenied, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: v.cause, Message: what}}
}
