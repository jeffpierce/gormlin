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
	if h.editor == nil {
		return reply, errors.New("review: configure an editor executable in Admin before opening files")
	}
	config := h.editor()
	if !filepath.IsAbs(config.Executable) {
		return reply, errors.New("review: configure an absolute editor executable in Admin")
	}
	info, err := os.Stat(config.Executable)
	if err != nil {
		return reply, err
	}
	if !info.Mode().IsRegular() {
		return reply, errors.New("review: configured editor is not an executable file")
	}
	// Opening the configured interactive editor is the requested effect. There
	// is no shell command parsing and no provider-controlled executable.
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
	h.log.InfoContext(ctx, "review editor launch", "module", "review", "task_id", reply.TaskID, "proposal_id", proposal.ID, "config_revision", config.Revision, "pid", pid, "state", reply.State, "cause", reply.Error, "settled_at", time.Now().UTC())
	return reply, err
}
