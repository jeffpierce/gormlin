package dag

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The run's retained input and the ongoing admission must own separate live
// graphs, including host-only fields. The generated plan uses bounded task
// instructions/dependency input and text blocks. Copy before any worktree or
// child effect without introducing a new serialized-size acceptance limit.
func detachAdmissionPlan(plan taskAdmissionPlan) (taskAdmissionPlan, error) {
	var out taskAdmissionPlan
	w := liveRunWalker{limit: ^uint64(0)}
	copy, err := w.walk(reflect.ValueOf(plan), 0, true)
	if err != nil {
		return out, err
	}
	return copy.Interface().(taskAdmissionPlan), nil
}

func retainedAdmissionAttempt(id seam.OpaqueID, plan taskAdmissionPlan, wt *worktreeDoc) *attemptDoc {
	return &attemptDoc{ID: id, Ordinal: plan.Ordinal, State: "pending", Reason: "admission_incomplete", AdmissionPending: &plan.Command,
		ConfigRevision: plan.Command.ExpectedConfigRevision, CreatedAt: now(), Deps: plan.Dependencies, Worktree: wt, Level: plan.Level,
		InputContext: append([]attemptInputContext(nil), plan.InputContext...)}
}

func (s *Store) retainAdmittedChild(ctx context.Context, runID, taskID, attemptID seam.OpaqueID, child seam.ChildAdmission) error {
	retained := detachChildAdmission(child)
	return s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t, a := r.attempt(attemptID)
		if a == nil || t.Current != attemptID {
			return held("active_attempt", "The reserved attempt changed before child retention.")
		}
		a.Admission, a.WorkOriginID, a.ChildReceiptID = &retained, retained.WorkOriginID, retained.ReceiptID
		if r.StopRequested || a.CancelRequested {
			queueAttemptCancel(r, t, a)
		}
		r.touch()
		r.appendLog("child_retained", string(taskID), string(attemptID), "", "")
		return nil
	})
}

func detachChildAdmission(child seam.ChildAdmission) seam.ChildAdmission {
	out := child
	if child.ParentWorkOriginID != nil {
		value := *child.ParentWorkOriginID
		out.ParentWorkOriginID = &value
	}
	if child.Attachment != nil {
		value := *child.Attachment
		out.Attachment = &value
	}
	if child.Upstream != nil {
		value := *child.Upstream
		out.Upstream = &value
	}
	out.RouteModel = seam.CloneRouteModelCoordinate(child.RouteModel)
	// The public clone helper normalizes empty capability collections to nil;
	// retain their exact presence here because this is an identity snapshot.
	if child.RouteModel != nil && child.RouteModel.Capabilities != nil {
		source, target := child.RouteModel.Capabilities, out.RouteModel.Capabilities
		if source.InputModalities != nil && target.InputModalities == nil {
			target.InputModalities = []string{}
		}
		if source.Effort != nil && source.Effort.Levels != nil && target.Effort.Levels == nil {
			target.Effort.Levels = map[string]seam.ModelCapabilitySupport{}
		}
		if source.Thinking != nil {
			if source.Thinking.Types != nil && target.Thinking.Types == nil {
				target.Thinking.Types = map[string]seam.ModelCapabilitySupport{}
			}
			if source.Thinking.Values != nil && target.Thinking.Values == nil {
				target.Thinking.Values = []seam.ModelThinkingValue{}
			}
		}
	}
	return out
}
