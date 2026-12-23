package dag

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// dependencyContextSchema is v2: items carry the predecessor's final report
	// instead of its whole transcript (v1 embedded `response`). Dependents read
	// the block as text only.
	dependencyContextSchema = "gormlin.dag.dependency-context.v2"
	// A dependency's final text is bounded like the parent-inbox delivery of
	// spawn_agent results (childreport.MaxReportBytes, 32 KiB) so both paths
	// show a child's report the same way.
	dependencyFinalTextMax = childreport.MaxReportBytes
	// The whole block is bounded so fan-in over many predecessors stays a small
	// fraction of the smallest context window; the per-item final-text cap
	// shrinks (floor dependencyFinalTextFloor) to fit it.
	dependencyContextBudget  = 256 << 10
	dependencyFinalTextFloor = 2 << 10
	// log_suggested notes are each <= 4096 bytes; at most this
	// many bytes of them (newest first) ride with each dependency.
	dependencyReportsMax = 8 << 10
)

type dependencyReport struct {
	Sequence int    `json:"sequence"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
}

type dependencyTranscript struct {
	Blocks      int    `json:"blocks"`
	ToolCalls   int    `json:"tool_calls"`
	ToolResults int    `json:"tool_results"`
	Bytes       int    `json:"bytes"`
	Note        string `json:"note"`
}

type dependencyItem struct {
	Ref                  seam.DAGDependencyRef  `json:"ref"`
	TaskKey              string                 `json:"task_key"`
	Source               seam.ChildResultSource `json:"source"`
	Outcome              seam.Outcome           `json:"outcome"`
	ChildConversationID  seam.OpaqueID          `json:"child_conversation_id"`
	FinalReport          string                 `json:"final_report,omitempty"`
	FinalReportBytes     int                    `json:"final_report_bytes"`
	FinalReportTruncated bool                   `json:"final_report_truncated,omitempty"`
	FinalReportImages    int                    `json:"final_report_images,omitempty"`
	WorkerReports        []dependencyReport     `json:"worker_reports,omitempty"`
	WorkerReportsOmitted int                    `json:"worker_reports_omitted,omitempty"`
	Transcript           dependencyTranscript   `json:"transcript_elided"`
	fullFinal            string
}

const dependencyTranscriptNote = "The predecessor's full transcript is not included; it is retained unchanged under ref.result_id and child_conversation_id."

// shapeDependency reduces one predecessor's observation to its final report,
// its log_suggested notes, its outcome and transcript counts. The final report
// of a task finished with task_complete already holds that report.
func shapeDependency(run *runDoc, dep seam.DAGDependencyRef, key string, obs seam.ChildResultObservation) dependencyItem {
	it := dependencyItem{Ref: dep, TaskKey: key, Source: obs.Source, Outcome: obs.Outcome, ChildConversationID: obs.Child.ConversationID,
		Transcript: dependencyTranscript{Note: dependencyTranscriptNote}}
	if k := obs.ResponseKept; k != nil {
		// The run is in the child's transcript; its counts were taken when it was cut out of the result.
		it.Transcript.Bytes, it.Transcript.Blocks, it.Transcript.ToolCalls, it.Transcript.ToolResults = k.Bytes, k.Blocks, k.ToolCalls, k.ToolResults
	} else if obs.Response != nil {
		if raw, err := json.Marshal(obs.Response); err == nil {
			it.Transcript.Bytes = len(raw)
		}
		it.Transcript.Blocks = len(obs.Response.Blocks)
		for _, b := range obs.Response.Blocks {
			switch b.Type {
			case seam.ContentBlockToolUse:
				it.Transcript.ToolCalls++
			case seam.ContentBlockToolResult:
				it.Transcript.ToolResults++
			}
		}
	}
	// Same selection as the parent-inbox delivery: a qualified report reference
	// is authoritative; only observations captured before references existed
	// fall back to the text after the last tool block.
	report := childreport.ObservationReport(obs)
	if report != nil {
		var joined strings.Builder
		for _, b := range report.Blocks {
			if b.Type == seam.ContentBlockText {
				joined.WriteString(b.Text)
			}
		}
		it.fullFinal = joined.String()
		it.FinalReportImages = len(childreport.ImageReferences(*report))
	}
	it.FinalReportBytes = len(it.fullFinal)
	if _, a := run.attempt(dep.AttemptID); a != nil {
		reports := a.Reports
		if ref := obs.FinalAssistantReport; ref != nil && ref.Kind == seam.AssistantReportTask {
			// The final report already opens with the task_complete text.
			reports = slices.DeleteFunc(slices.Clone(reports), func(r reportDoc) bool { return r.Kind == reportCompleted })
		}
		kept, size := 0, 0
		for i := len(reports) - 1; i >= 0 && size+len(reports[i].Text) <= dependencyReportsMax; i-- {
			size += len(reports[i].Text)
			kept++
		}
		for _, r := range reports[len(reports)-kept:] {
			it.WorkerReports = append(it.WorkerReports, dependencyReport{Sequence: r.Sequence, Kind: r.Kind, Text: r.Text})
		}
		it.WorkerReportsOmitted = len(reports) - kept
	}
	return it
}

func (s *Store) dependencyContent(ctx context.Context, producer *conversation.WorkProducer, run *runDoc, taskID seam.OpaqueID, instructions string, deps []seam.DAGDependencyRef) (seam.Content, error) {
	if len(deps) == 0 {
		// No dependencies: an empty context block carries nothing and models echo it.
		return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: instructions}}}, nil
	}
	items := make([]dependencyItem, 0, len(deps))
	for _, dep := range deps {
		t := run.task(dep.TaskID)
		if t == nil {
			return seam.Content{}, invalid("dependency_task", "A dependency task does not exist.")
		}
		obs, err := s.conversations.ReadChildResult(ctx, producer, dep.ResultID)
		if err != nil {
			return seam.Content{}, err
		}
		items = append(items, shapeDependency(run, dep, t.Key, obs))
	}
	// One cap for every item's final text: the 32 KiB ceiling, lowered so the
	// block fits dependencyContextBudget after each item's fixed metadata.
	fixed := 0
	for _, it := range items {
		raw, err := json.Marshal(it)
		if err != nil {
			return seam.Content{}, err
		}
		fixed += len(raw)
	}
	textCap := min(dependencyFinalTextMax, max(dependencyFinalTextFloor, (dependencyContextBudget-fixed)/len(items)))
	before := 0
	for i := range items {
		before += items[i].Transcript.Bytes
	}
	// The block must fit the child input bound with the instructions. When it does not, the final reports
	// are cut further (halving the cap), then the worker reports are dropped; the task is never held for it.
	shape := func(cap int) (int, []byte, error) {
		capped := 0
		for i := range items {
			it := &items[i]
			it.FinalReport, it.FinalReportTruncated = childreport.BoundUTF8(it.fullFinal, cap)
			if it.FinalReportTruncated {
				capped++
			}
		}
		b, err := json.Marshal(struct {
			Schema string           `json:"schema"`
			Data   []dependencyItem `json:"data"`
		}{dependencyContextSchema, items})
		return capped, b, err
	}
	capped, b, err := shape(textCap)
	if err != nil {
		return seam.Content{}, err
	}
	shrunk := ""
	for textCap > 0 && len(b)+len(instructions) > seam.MaxWorkCommandBytes {
		textCap /= 2
		shrunk = "final_reports_cut"
		if capped, b, err = shape(textCap); err != nil {
			return seam.Content{}, err
		}
	}
	if len(b)+len(instructions) > seam.MaxWorkCommandBytes {
		for i := range items {
			items[i].WorkerReportsOmitted += len(items[i].WorkerReports)
			items[i].WorkerReports = nil
		}
		shrunk = "final_reports_cut_and_worker_reports_dropped"
		if capped, b, err = shape(textCap); err != nil {
			return seam.Content{}, err
		}
	}
	for i := range items {
		items[i].fullFinal = ""
	}
	per := make([]string, 0, len(items))
	for _, it := range items {
		raw, _ := json.Marshal(it)
		mark := ""
		if it.FinalReportTruncated {
			mark = "(capped)"
		}
		per = append(per, fmt.Sprintf("%s=%d>%d%s", it.TaskKey, it.Transcript.Bytes, len(raw), mark))
	}
	s.admissionLogger(ctx).Info("DAG dependency context shaped", "module", "dag", "run_id", run.RunID, "task_id", taskID,
		"dependencies", len(items), "transcript_bytes_before", before, "context_bytes_after", len(b), "final_text_cap", textCap,
		"items_capped", capped, "any_capped", capped > 0, "per_dependency", strings.Join(per, " "),
		"effect", "each dependency carries its final report only; full transcript stays under its result_id")
	if shrunk != "" {
		s.admissionLogger(ctx).Warn("DAG dependency context cut to fit the child input bound", "module", "dag", "run_id", run.RunID, "task_id", taskID,
			"context_bytes_after", len(b), "instructions_bytes", len(instructions), "limit", seam.MaxWorkCommandBytes, "final_text_cap", textCap, "cut", shrunk,
			"effect", "the task starts with the shortened predecessor reports; each full result stays under its result_id")
	}
	return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: instructions}, {Type: seam.ContentBlockText, Text: string(b)}}}, nil
}
