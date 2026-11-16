package review

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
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
	// Opening a file is a read, not a persisted review operation.
	h.book.mu.Lock()
	err := h.book.sync()
	if err == nil {
		var row *proposalRow
		row, err = h.book.proposal(string(command.ProposalID), string(endpoint.PrincipalID))
		if err == nil {
			proposal = row.Proposal
		}
	}
	h.book.mu.Unlock()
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
	if !filepath.IsAbs(config.Executable) {
		return refuse("No editor was found. Set one in Admin to open files.", nil)
	}
	info, err := os.Stat(config.Executable)
	if err != nil {
		return refuse("The editor program could not be found. Check the editor set in Admin.", err)
	}
	if !info.Mode().IsRegular() {
		return refuse("The editor set in Admin is not a program file.", nil)
	}
	// Opening the editor is the requested effect. There is no shell command
	// parsing and no provider-controlled executable.
	process := procspawn.Command(config.Executable, append(append([]string(nil), config.Arguments...), path)...)
	process.Dir = filepath.Dir(path)
	err = process.Start()
	pid := 0
	if err == nil {
		pid = process.Process.Pid
		err = process.Process.Release()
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
