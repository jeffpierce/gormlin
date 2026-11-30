package dag

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingAdmissionHostFieldsSurviveMutationAndCopy(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	attachment := &seam.AttachmentCoordinate{AttachmentID: "attachment", Endpoint: seam.SurfaceEndpoint{HostID: "original-host"}}
	command := &seam.ChildCreateCommand{CommandID: "child-command", OriginalAttachment: attachment, Input: seam.Content{Blocks: []seam.ContentBlock{{
		Type: seam.ContentBlockToolResult, HostPromptMetadata: true,
		ToolResult: &seam.ToolResult{EndTurn: true, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "nested", HostGoalControlMetadata: true}}}},
	}}}}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", Attempts: []*attemptDoc{
		{ID: "first", AdmissionPending: command}, {ID: "second", AdmissionPending: command},
	}}}}
	s := &Store{homes: h, log: slog.Default()}
	if err := s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	if err := s.mutate("run", func(r *runDoc) error { r.State = "held"; return nil }); err != nil {
		t.Fatal(err)
	}
	attachment.Endpoint.HostID = "changed-source"
	command.Input.Blocks[0].HostPromptMetadata = false
	command.Input.Blocks[0].ToolResult.EndTurn = false
	command.Input.Blocks[0].ToolResult.Content.Blocks[0].HostGoalControlMetadata = false
	check := func() {
		t.Helper()
		if err := s.read("run", func(r *runDoc) error {
			first := r.Tasks[0].Attempts[0].AdmissionPending
			second := r.Tasks[0].Attempts[1].AdmissionPending
			if first.OriginalAttachment == nil || first.OriginalAttachment == attachment || first.OriginalAttachment != second.OriginalAttachment || first.OriginalAttachment.Endpoint.HostID != "original-host" || !first.Input.Blocks[0].HostPromptMetadata || !first.Input.Blocks[0].ToolResult.EndTurn || !first.Input.Blocks[0].ToolResult.Content.Blocks[0].HostGoalControlMetadata {
				t.Fatal("mutation lost or aliased pending child host fields")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check()
	copy, err := s.copyRun("run")
	if err != nil {
		t.Fatal(err)
	}
	copied := copy.Tasks[0].Attempts[0].AdmissionPending
	copied.OriginalAttachment.Endpoint.HostID = "changed-copy"
	copied.Input.Blocks[0].HostPromptMetadata = false
	copied.Input.Blocks[0].ToolResult.EndTurn = false
	copied.Input.Blocks[0].ToolResult.Content.Blocks[0].HostGoalControlMetadata = false
	check()
	if err := s.mutate("run", func(r *runDoc) error { r.State = "running"; return nil }); err != nil {
		t.Fatal(err)
	}
	check()
}
