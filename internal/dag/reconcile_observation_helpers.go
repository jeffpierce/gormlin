package dag

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resultReason and sourceRank are the shared source projection policy used by
// reconciliation and effective-attempt selection. Keeping them together makes
// the precedence fence explicit and keeps the reconcile coordinator small.
func resultReason(o seam.ChildResultObservation) string {
	if turn := o.TaskTurn; turn != nil && turn.EndedBy != "" {
		return seam.CauseNotFinished + ": " + turn.EndedBy
	}
	reason := string(o.Outcome)
	if o.Error != nil && o.Error.UnderlyingCause.Type != "" {
		reason = o.Error.UnderlyingCause.Type
		if o.Error.Code != "" {
			reason = string(o.Error.Code) + ": " + reason // the typed code and the cause token both reach the task detail
		}
	} else if o.Hold != nil && o.Hold.Reason != "" {
		reason = o.Hold.Reason
	}
	reason = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(reason, "\r", " "), "\n", " "))
	if len(reason) > 256 {
		reason = reason[:256]
	}
	return reason
}

func sourceRank(observation seam.ChildResultObservation) int {
	switch observation.Source.Kind {
	case "native_local_abandon", "ordinary_local_abandon":
		return 7
	case "recovered_completion":
		return 6
	case "provider_result":
		if observation.Outcome == seam.OutcomeCompleted {
			return 5
		}
		return 3
	case "recovery_retirement":
		return 4
	case "unadmitted_stop", "operator_work_stop", "restart_interrupted":
		return 2
	case "admission_decision":
		return 1
	}
	return 0
}

func preferredObservation(old, next seam.ChildResultObservation) bool {
	if old.ResultID == "" {
		return true
	}
	ro, rn := sourceRank(old), sourceRank(next)
	return rn > ro || (rn == ro && next.ResultSequence > old.ResultSequence)
}
