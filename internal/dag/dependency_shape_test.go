package dag

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A predecessor's tool rounds must not ride into the dependent's first request
// (gormlin_bugs:128: 3.79M tokens for 7 dependencies); only its final report does.
func TestShapeDependencyDropsTranscript(t *testing.T) {
	huge := strings.Repeat("x", 1<<20)
	obs := seam.ChildResultObservation{Outcome: seam.OutcomeCompleted, Response: &seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "looking"},
		{Type: seam.ContentBlockToolUse},
		{Type: seam.ContentBlockToolResult, Text: huge},
		{Type: seam.ContentBlockText, Text: "FINAL REPORT"},
	}}}
	run := &runDoc{Tasks: []*taskDoc{{ID: "t", Attempts: []*attemptDoc{{ID: "a", Reports: []reportDoc{{Sequence: 1, Kind: "completed", Text: "done"}}}}}}}
	it := shapeDependency(run, seam.DAGDependencyRef{TaskID: "t", AttemptID: "a", ResultID: "r"}, "k", obs)
	if it.fullFinal != "FINAL REPORT" || it.Transcript.ToolCalls != 1 || it.Transcript.ToolResults != 1 || it.Transcript.Bytes < 1<<20 {
		t.Fatalf("shaped item = %+v", it)
	}
	if len(it.WorkerReports) != 1 || it.WorkerReports[0].Text != "done" {
		t.Fatalf("worker reports = %+v", it.WorkerReports)
	}
}
