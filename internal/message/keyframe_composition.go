package message

import "github.com/jeffpierce/gormlin/internal/seam"

// The worker owns these parts for one operation. Before the first provider
// send, a refreshed measured stamp preserves prepared context without parsing
// host metadata or untrusted Palace text out of the rendered string.
type harnessKeyframeParts struct {
	stamp                      string
	context                    string
	sent                       bool
	appends                    []seam.HostPromptAppend
	relatedGoalContextAppended bool
}

func (job *dispatchJob) setHarnessKeyframe(req *seam.DispatchRequest, stamp string) {
	if job.keyframe == nil {
		job.keyframe = &harnessKeyframeParts{}
	}
	if !job.keyframe.sent {
		job.keyframe.stamp = stamp
	}
	req.Keyframe = job.keyframe.stamp + job.keyframe.context
}

// freezeHarnessKeyframe records the exact projection used by a provider call.
// Later tool redispatches keep that sent prefix byte-stable.
func (job *dispatchJob) freezeHarnessKeyframe(sent string) {
	if job.keyframe == nil {
		job.keyframe = &harnessKeyframeParts{}
	}
	if !job.keyframe.sent {
		job.keyframe.stamp = sent
		job.keyframe.context = ""
	}
	job.keyframe.sent = true
}

func (job *dispatchJob) preserveSentHarnessKeyframe(req *seam.DispatchRequest) {
	if job.keyframe != nil && job.keyframe.sent {
		req.Keyframe = job.keyframe.stamp
		req.HostPromptAppends = cloneHostPromptAppends(job.keyframe.appends)
	}
}

func (job *dispatchJob) sentHarnessKeyframe() *string {
	if job.keyframe == nil || !job.keyframe.sent || job.binding.ExecutionMode != seam.ExecutionModeOrdinary {
		return nil
	}
	value := job.keyframe.stamp
	return &value
}

func (job *dispatchJob) replaceUnsentHarnessKeyframe(req *seam.DispatchRequest, rendered string) {
	if job.keyframe == nil || job.keyframe.sent {
		return
	}
	job.keyframe.stamp, job.keyframe.context = rendered, ""
	req.Keyframe = rendered
}

func (job *dispatchJob) appendHarnessContext(req *seam.DispatchRequest, context string) {
	if job.keyframe == nil {
		// Callers preparing a request without a harness stamp retain their
		// existing text; only the normal dispatch owns a refreshable stamp.
		req.Keyframe += context
		return
	}
	if job.keyframe.sent {
		sequence := uint64(0)
		if req.WorkingTurns != nil && len(req.WorkingTurns.Turns) > 0 {
			sequence = req.WorkingTurns.Turns[len(req.WorkingTurns.Turns)-1].Sequence
		}
		job.keyframe.appends = append(job.keyframe.appends, seam.HostPromptAppend{AfterSequence: sequence, Text: context})
		req.HostPromptAppends = cloneHostPromptAppends(job.keyframe.appends)
		return
	}
	job.keyframe.context += context
	req.Keyframe = job.keyframe.stamp + job.keyframe.context
}

func (job *dispatchJob) sentHarnessAppends() []seam.HostPromptAppend {
	if job.keyframe == nil || !job.keyframe.sent || job.binding.ExecutionMode != seam.ExecutionModeOrdinary {
		return nil
	}
	return cloneHostPromptAppends(job.keyframe.appends)
}

func cloneHostPromptAppends(appends []seam.HostPromptAppend) []seam.HostPromptAppend {
	return append([]seam.HostPromptAppend(nil), appends...)
}

// Materialize only after policy admission: a parked request must retain the
// typed frames, not a JSON copy of blocks stripped of HostPromptMetadata.
func (job *dispatchJob) freezeProviderPrompt(req *seam.DispatchRequest) {
	if req.Binding.ExecutionMode != seam.ExecutionModeOrdinary {
		job.preserveSentHarnessKeyframe(req)
		job.freezeHarnessKeyframe(req.Keyframe)
		return
	}
	job.freezeHarnessKeyframe(req.Keyframe)
	job.keyframe.appends = cloneHostPromptAppends(req.HostPromptAppends)
	req.History = req.History.WithRetainedContextSummary(req.ContextSummary).WithRetainedSentKeyframes()
	req.ContextSummary = ""
	// The usage estimate sees the rendered blocks; do not count them twice.
	for i := range req.History.Entries {
		req.History.Entries[i].SentKeyframe, req.History.Entries[i].HostPromptAppends = nil, nil
	}
}
