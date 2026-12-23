package dag

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxReportText = 4096

var (
	_ seam.DAGWorkerReports  = (*Store)(nil)
	_ seam.DAGTaskCompletion = (*Store)(nil)
)

// LogWorkerReport records what a worker suggests next (kind "suggested") on
// its own current attempt, in the run's job file. The worker is identified by
// the accepted tool caller, never by an argument, so one worker cannot write
// another's report.
func (s *Store) LogWorkerReport(ctx context.Context, actor seam.LiveControlActor, kind, text string) (seam.DAGWorkerReport, error) {
	if kind != reportSuggested {
		return seam.DAGWorkerReport{}, invalid("report_kind", "A worker report is a suggestion. Call task_complete to report finished work.")
	}
	if text == "" || !utf8.ValidString(text) {
		return seam.DAGWorkerReport{}, invalid("report_text", "A worker report needs 1 to 4096 bytes of text.")
	}
	return s.recordWorkerReport(ctx, actor, kind, text, maxReportText)
}

// CompleteTask marks the calling worker's own current attempt finished with its
// report; the attempt ends when the turn that called it does. A second call in
// the same attempt replaces the report. A reviewer finishes with its verdict.
func (s *Store) CompleteTask(ctx context.Context, actor seam.LiveControlActor, report string) (seam.DAGWorkerReport, error) {
	if strings.TrimSpace(report) == "" || !utf8.ValidString(report) {
		return seam.DAGWorkerReport{}, invalid("report_text", "task_complete needs a report: what was done and what was not.")
	}
	return s.recordWorkerReport(ctx, actor, reportCompleted, report, maxTaskReport)
}

func (s *Store) recordWorkerReport(ctx context.Context, actor seam.LiveControlActor, kind, text string, limit int) (seam.DAGWorkerReport, error) {
	originalBytes := len(text)
	text = truncateDAGWorkerTextTo(text, limit)
	target, err := s.qualifyWorkerOrigin(ctx, seam.DAGWorkerIdentity{OperationID: actor.OperationID, ToolCallID: actor.ToolCallID,
		StandingAgentID: actor.StandingAgentID, ConfigRevision: actor.ConfigRevision, Origin: actor.Origin}, false)
	if err != nil {
		s.log.Log(ctx, refusalLevel(err), "DAG worker report refused", refusalAttrs(err, "report not recorded", "module", "dag", "kind", kind, "operation_id", actor.OperationID, "cause", diagnosticCause(err))...)
		return seam.DAGWorkerReport{}, err
	}
	var out reportDoc
	replaced := false
	err = s.mutate(target.RunID, func(r *runDoc) error {
		t, a := r.attempt(target.AttemptID)
		if a == nil {
			return invalid("report_attempt", "The reporting worker's attempt no longer exists.")
		}
		if kind == reportCompleted && t.Spec.Reviews != "" && a.Verdict == nil {
			return invalid("review_verdict_missing", "This task reviews another task. Finish it with dag log_verdict: decision accept or reject, and text for the reasons.")
		}
		if kind == reportCompleted {
			if err := stoppedBeforeReport(ctx, r, a); err != nil {
				return err
			}
		}
		at := len(a.Reports)
		if kind == reportCompleted {
			for i, prior := range a.Reports {
				if prior.Kind == kind {
					at, replaced = i, true
				}
			}
		}
		out = reportDoc{Sequence: at + 1, Kind: kind, Text: text, CreatedAt: now()}
		if at < len(a.Reports) {
			a.Reports[at] = out
		} else {
			a.Reports = append(a.Reports, out)
		}
		r.appendLog("worker_"+kind, string(target.TaskID), string(target.AttemptID), "", "")
		r.touch()
		return nil
	})
	if err != nil {
		s.log.Log(ctx, refusalLevel(err), "DAG worker report refused", refusalAttrs(err, "report not recorded", "module", "dag", "kind", kind, "run_id", target.RunID, "task_id", target.TaskID,
			"attempt_id", target.AttemptID, "operation_id", actor.OperationID, "cause", diagnosticCause(err))...)
		return seam.DAGWorkerReport{}, err
	}
	if len(text) != originalBytes {
		s.log.Info("DAG worker text truncated", "module", "dag", "receipt", true, "field", "report_text", "run_id", target.RunID,
			"task_id", target.TaskID, "original_bytes", originalBytes, "kept_bytes", len(text))
	}
	s.log.Info("DAG worker report logged", "module", "dag", "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID,
		"operation_id", actor.OperationID, "kind", kind, "sequence", out.Sequence, "bytes", len(text), "replaced", replaced)
	return seam.DAGWorkerReport{Sequence: out.Sequence, Kind: seam.DAGWorkerReportKind(kind), Text: text, CreatedAt: parseTime(out.CreatedAt)}, nil
}

// finishedByWorker reports whether the attempt's worker finished its task, and
// the report it gave.
func finishedByWorker(t *taskDoc, a *attemptDoc) (report string, finished bool) {
	for _, r := range a.Reports {
		if r.Kind == reportCompleted {
			return r.Text, true
		}
	}
	return "", t.Spec.Reviews != "" && a.Verdict != nil
}

// stoppedBeforeReport refuses a worker's task_complete, or a reviewer's
// verdict, that arrives after a Stop or cancel: the Stop is the attempt's
// outcome. Deciding it here, where the report is saved, is what lets a saved
// report stand however its turn ends (JudgeTaskTurn).
func stoppedBeforeReport(ctx context.Context, r *runDoc, a *attemptDoc) error {
	var request seam.CancelRequest
	if a.CancelRequested || r.StopRequested || errors.As(context.Cause(ctx), &request) {
		return invalid("report_after_stop", "This task was stopped before it was finished, so the report was not recorded.")
	}
	return nil
}

func truncateDAGWorkerText(text string) string { return truncateDAGWorkerTextTo(text, maxReportText) }
func truncateDAGWorkerTextTo(text string, limit int) string {
	originalBytes := len(text)
	if originalBytes <= limit {
		return text
	}
	prefixBytes := limit
	for prefixBytes > 0 && !utf8.RuneStart(text[prefixBytes]) {
		prefixBytes--
	}
	for {
		marker := fmt.Sprintf("[cut at %d of %d bytes]", prefixBytes, originalBytes)
		if prefixBytes > 0 {
			marker = " " + marker
		}
		if prefixBytes+len(marker) <= limit {
			return text[:prefixBytes] + marker
		}
		_, size := utf8.DecodeLastRuneInString(text[:prefixBytes])
		prefixBytes -= size
	}
}
