package runartifacts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RefreshOutcome is what one RefreshRunEvidence did; the evidence sweep counts it in its receipt
// (dagcontrol/run_evidence_wait.go).
type RefreshOutcome struct {
	Unchanged bool   // the run ended and its evidence record is at its current revision: nothing was read or copied
	Bytes     int64  // bytes this refresh copied into the object store
	Recorded  bool   // the run ended and its evidence record was written
	Pending   string // why a run that ended was not recorded (it is exported again at the next start); "" otherwise
}

// outputCloseGrace is how long after a command job ends its output capture may still be closing. An ended job whose
// capture is still open after that never closes (its process died); its output stays a resource, as before.
const outputCloseGrace = 2 * time.Minute

// RefreshRunEvidence exports what a run's evidence lacks: its transcripts (CaptureRunTranscripts) and the output of
// its finished command jobs. A run that ended and has not changed since its evidence was recorded is not read at all
// (evidence_record.go says what counts as a change).
func (s *Store) RefreshRunEvidence(ctx context.Context, runID seam.OpaqueID) (RefreshOutcome, error) {
	var out RefreshOutcome
	if s == nil || s.mem == nil || s.jobs == nil || runID == "" {
		return out, fmt.Errorf("run artifacts: invalid evidence refresh target")
	}
	info, infoErr := s.sources.ReadRun(ctx, runID)
	ended := infoErr == nil && info.Finished()
	if ended {
		if revision, recorded := s.recordedRevision(runID); recorded && revision == info.Revision {
			out.Unchanged = true
			return out, nil
		} else if recorded {
			s.log.WarnContext(ctx, "run evidence exported again", "run_id", runID, "cause", "run_changed_after_export", "recorded_revision", revision,
				"run_revision", info.Revision, "run_state", info.State, "effect", "its transcripts and command output are read again, copied only where they changed, and its record rewritten")
		} else {
			s.log.DebugContext(ctx, "run evidence export", "run_id", runID, "cause", "no_record", "run_revision", info.Revision, "run_state", info.State)
		}
	}
	before := s.mem.copiedSources(runID)
	pending := ""
	if err := s.CaptureRunTranscripts(ctx, runID); dag.TranscriptTargetMoved(err) {
		pending = "transcript_target_moved"
		s.deferOnMove("transcript:"+string(runID), "run transcript evidence refresh deferred", append([]any{"run_id", runID}, errorAttrs(err)...)...)
	} else if err != nil && missingConversation(err) {
		// One target is gone; independent targets may already have exported.
		if !onlyMissingConversations(err) {
			pending = "transcript_not_exported"
		}
		s.settleOnGone("transcript:"+string(runID), "run transcript evidence incomplete: a conversation no longer exists", append([]any{"run_id", runID}, errorAttrs(err)...)...)
	} else if err != nil {
		pending = "transcript_not_exported"
		s.warnOnTransition("transcript:"+string(runID), "run transcript evidence refresh incomplete", append([]any{"run_id", runID}, errorAttrs(err)...)...)
	} else {
		s.noted.Recover(s.log, "transcript:"+string(runID), "run transcript evidence refresh recovered", "run_id", runID, "receipt", true)
	}
	jobs, err := s.jobs.JobsForRun(ctx, runID)
	if err != nil {
		return out, err
	}
	for _, job := range jobs {
		_, err = s.CaptureRunArtifactEvidence(ctx, seam.RunArtifactEvidenceCapture{RunID: runID, ResourceID: job.JobID, AttemptID: job.JobAttemptID})
		if err != nil && !isArtifactCause(err, "evidence_incomplete") {
			s.warnOnTransition("output:"+string(runID)+":"+string(job.JobID), "run output evidence refresh incomplete", append([]any{"run_id", runID, "resource_id", job.JobID, "attempt_id", job.JobAttemptID}, errorAttrs(err)...)...)
		}
		if cause := outputUnsettled(job, err); cause != "" && pending == "" {
			pending = cause
		}
	}
	out.Bytes = s.mem.copiedBytesSince(runID, before)
	if !ended {
		return out, nil
	}
	if pending != "" {
		out.Pending = pending
		s.log.InfoContext(ctx, "run evidence not recorded", "run_id", runID, "cause", pending, "run_revision", info.Revision, "run_state", info.State,
			"effect", "what was exported shows on the Board; the run is exported again at the next start")
		return out, nil
	}
	if err = s.saveEvidenceRecord(ctx, info, runID); err != nil {
		out.Pending = "record_not_saved"
		s.log.WarnContext(ctx, "run evidence record not saved", "run_id", runID, "cause", err.Error(), "effect", "what was exported shows on the Board; the run is exported again at the next start")
		return out, nil
	}
	out.Recorded = true
	return out, nil
}

// outputUnsettled says why a command job's output may still be exported later, or "" when it never will be (it was
// exported, or nothing about it can change: no capture, no observed exit, a capture that never closed).
func outputUnsettled(job seam.JobRecord, err error) string {
	switch {
	case err == nil:
		return ""
	case job.State != seam.JobTerminal:
		return "command_job_not_ended"
	case job.Output != nil && (!job.Output.Closed || !job.Output.DrainComplete) && time.Since(job.UpdatedAt) < outputCloseGrace:
		return "command_output_closing"
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "internal/runartifacts" {
		return "" // this package's own refusal: a property of the ended job that does not change
	}
	return "command_output_not_exported"
}

// onlyMissingConversations reports whether every failure joined in err is a conversation that no longer exists.
func onlyMissingConversations(err error) bool {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return missingConversation(err)
	}
	for _, e := range joined.Unwrap() {
		if !onlyMissingConversations(e) {
			return false
		}
	}
	return true
}

// copiedSources is the source id and digest of every retained copy the run has now.
func (m *memory) copiedSources(run seam.OpaqueID) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for _, r := range m.exports {
		if r.Run == run && !r.Referenced {
			out[string(r.Source)+"\x00"+r.Digest] = true
		}
	}
	return out
}

// copiedBytesSince is the size of the run's retained copies that were not in before.
func (m *memory) copiedBytesSince(run seam.OpaqueID, before map[string]bool) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, r := range m.exports {
		if r.Run == run && !r.Referenced && !before[string(r.Source)+"\x00"+r.Digest] {
			n += r.Size
		}
	}
	return n
}
