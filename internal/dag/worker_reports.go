package dag

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxReportText = 4096

var _ seam.DAGWorkerReports = (*Store)(nil)

// LogWorkerReport records what a worker finished (kind "completed") or suggests
// next (kind "suggested") on its own current attempt, in the run's job file.
// The worker is identified by the accepted tool caller, never by an argument,
// so one worker cannot write another's report.
func (s *Store) LogWorkerReport(ctx context.Context, actor seam.LiveControlActor, kind, text string) (seam.DAGWorkerReport, error) {
	if kind != "completed" && kind != "suggested" {
		return seam.DAGWorkerReport{}, invalid("report_kind", "A worker report is either completed or suggested.")
	}
	if text == "" || !utf8.ValidString(text) {
		return seam.DAGWorkerReport{}, invalid("report_text", "A worker report needs 1 to 4096 bytes of text.")
	}
	originalBytes := len(text)
	text = truncateDAGWorkerText(text)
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
		out = reportDoc{Sequence: len(a.Reports) + 1, Kind: kind, Text: text, CreatedAt: now()}
		a.Reports = append(a.Reports, out)
		r.appendLog("worker_"+kind, string(target.TaskID), string(target.AttemptID), "", "")
		r.touch()
		return nil
	})
	if err != nil {
		return seam.DAGWorkerReport{}, err
	}
	if len(text) != originalBytes {
		s.log.Info("DAG worker text truncated", "module", "dag", "receipt", true, "field", "report_text", "run_id", target.RunID,
			"task_id", target.TaskID, "original_bytes", originalBytes, "kept_bytes", len(text))
	}
	s.log.Info("DAG worker report logged", "module", "dag", "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID,
		"kind", kind, "sequence", out.Sequence, "bytes", len(text))
	return seam.DAGWorkerReport{Sequence: out.Sequence, Kind: seam.DAGWorkerReportKind(kind), Text: text, CreatedAt: parseTime(out.CreatedAt)}, nil
}

func truncateDAGWorkerText(text string) string {
	originalBytes := len(text)
	if originalBytes <= maxReportText {
		return text
	}
	prefixBytes := maxReportText
	for prefixBytes > 0 && !utf8.RuneStart(text[prefixBytes]) {
		prefixBytes--
	}
	for {
		marker := fmt.Sprintf("[cut at %d of %d bytes]", prefixBytes, originalBytes)
		if prefixBytes > 0 {
			marker = " " + marker
		}
		if prefixBytes+len(marker) <= maxReportText {
			return text[:prefixBytes] + marker
		}
		_, size := utf8.DecodeLastRuneInString(text[:prefixBytes])
		prefixBytes -= size
	}
}
