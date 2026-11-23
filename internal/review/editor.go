package review

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/fileopen"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type EditorConfig struct {
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
	Revision   uint64   `json:"revision"`
}
type EditorReader func() EditorConfig

func (h *Host) openEditor(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	if command.CommandID == "" || command.ProposalID == "" || command.Feedback != "" {
		return seam.ReviewActionReceipt{}, errors.New("review: invalid editor command")
	}
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	var proposal Proposal
	// Opening a file is a read, not a persisted review operation; unlock still
	// pushes a run the sync below loaded or let go.
	if err := h.ready(ctx, "Host.openEditor"); err != nil {
		return reply, err
	}
	h.book.mu.Lock()
	err := h.book.sync()
	if err == nil {
		var row *proposalRow
		row, err = h.book.proposal(string(command.ProposalID), string(endpoint.PrincipalID))
		if err == nil {
			proposal = row.Proposal
		}
	}
	h.book.unlock()
	if err != nil {
		return reply, err
	}
	path, err := reviewEditorPath(proposal, command.LocationID, command.Path)
	if err != nil {
		return reply, err
	}
	// The reader supplies the editor set in Admin, or the system's own opener
	// for the file when none is set; an empty executable means neither exists.
	config := EditorConfig{}
	if h.editor != nil {
		config = h.editor()
	}
	refuse := func(message string, cause error) (seam.ReviewActionReceipt, error) {
		h.log.WarnContext(ctx, "review editor launch refused", "module", "review", "proposal_id", proposal.ID, "config_revision", config.Revision,
			"executable", filepath.Base(config.Executable), "decision", message, "cause", cause)
		return reply, errors.New(message)
	}
	// Opening the editor is the requested effect. There is no shell command
	// parsing and no provider-controlled executable.
	pid, err := fileopen.Launch(config.Executable, config.Arguments, path)
	var refusal *fileopen.Refusal
	if errors.As(err, &refusal) {
		return refuse(refusal.Message, refusal.Cause)
	}
	reply.State = "launched"
	if err != nil {
		reply.State, reply.Error = "failed", err.Error()
		if pid > 0 {
			reply.State = "interrupted"
		}
	}
	h.log.InfoContext(ctx, "review editor launch", "module", "review", "task_id", reply.TaskID, "proposal_id", proposal.ID, "config_revision", config.Revision, "executable", filepath.Base(config.Executable), "pid", pid, "state", reply.State, "cause", reply.Error, "settled_at", time.Now().UTC())
	return reply, err
}
