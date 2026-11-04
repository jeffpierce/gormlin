package dag

import (
	"context"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxReportText = 4096
	maxReports    = 32
)

var _ seam.DAGWorkerReports = (*Store)(nil)

// LogWorkerReport records what a worker finished (kind "completed") or suggests
// next (kind "suggested") on its own current attempt, in the run's job file.
// The worker is identified by the accepted tool caller, never by an argument,
// so one worker cannot write another's report.
func (s *Store) LogWorkerReport(ctx context.Context, actor seam.LiveControlActor, kind, text string) (seam.DAGWorkerReport, error) {
	if kind != "completed" && kind != "suggested" {
		return seam.DAGWorkerReport{}, invalid("report_kind", "A worker report is either completed or suggested.")
	}
	if text == "" || !utf8.ValidString(text) || len(text) > maxReportText {
		return seam.DAGWorkerReport{}, invalid("report_text", "A worker report needs 1 to 4096 bytes of text.")
	}
	target, err := s.qualifyWorkerOrigin(ctx, seam.DAGWorkerIdentity{OperationID: actor.OperationID, ToolCallID: actor.ToolCallID,
		StandingAgentID: actor.StandingAgentID, ConfigRevision: actor.ConfigRevision, Origin: actor.Origin}, false)
	if err != nil {
		s.log.Log(ctx, refusalLevel(err), "DAG worker report refused", refusalAttrs(err, "report not recorded", "module", "dag", "kind", kind, "operation_id", actor.OperationID, "cause", diagnosticCause(err))...)
		return seam.DAGWorkerReport{}, err
	}
	var out reportDoc
	err = s.mutate(target.RunID, func(r *runDoc) error {
		_, a := r.attempt(target.AttemptID)
		if a == nil {
			return invalid("report_attempt", "The reporting worker's attempt no longer exists.")
		}
		if len(a.Reports) >= maxReports {
			return invalid("report_bound", "This attempt already logged the maximum 32 reports.")
		}
		out = reportDoc{Sequence: len(a.Reports) + 1, Kind: kind, Text: text, CreatedAt: now()}
		a.Reports = append(a.Reports, out)
		r.appendLog("worker_"+kind, string(target.TaskID), string(target.AttemptID), "", "")
		r.touch()
		return nil
	})
	if err != nil {
		return seam.DAGWorkerReport{}, err
	}
	s.log.Info("DAG worker report logged", "module", "dag", "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID,
		"kind", kind, "sequence", out.Sequence, "bytes", len(text))
	return seam.DAGWorkerReport{Sequence: out.Sequence, Kind: seam.DAGWorkerReportKind(kind), Text: text, CreatedAt: parseTime(out.CreatedAt)}, nil
}
