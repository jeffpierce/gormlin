package review

import (
	"context"
	"encoding/json"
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
	if command.CommandID == "" || command.ProposalID == "" || command.Revision < 1 || command.Digest == "" || command.Feedback != "" {
		return seam.ReviewActionReceipt{}, errors.New("review: invalid editor command")
	}
	raw, err := json.Marshal(command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	requestDigest := digest(raw)
	if err := h.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	var proposal Proposal
	var replayed bool
	err = h.book.with(func() error {
		if a := h.book.actionByCommand(string(endpoint.PrincipalID), string(command.CommandID)); a != nil {
			reply.TaskID, reply.State, reply.Error = seam.OpaqueID(a.Task), a.State, a.Error
			if a.RequestDigest != requestDigest {
				return errors.New("review: changed editor command replay")
			}
			replayed = true
			return nil
		}
		row, e := h.book.proposal(string(command.ProposalID), string(endpoint.PrincipalID))
		if e != nil {
			return e
		}
		proposal = row.Proposal
		return nil
	})
	if replayed || err != nil {
		return reply, err
	}
	if command.Revision != proposal.Revision || command.Digest != proposal.reviewDigest() {
		return reply, errors.New("review: editor proposal identity is stale")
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
	intent, err := json.Marshal(struct {
		Command seam.ReviewCommand `json:"command"`
		Editor  EditorConfig       `json:"editor"`
		Path    string             `json:"path"`
	}{command, config, path})
	if err != nil {
		return reply, err
	}
	reply.TaskID, reply.State = seam.NewOpaqueID(), "launching"
	err = h.book.with(func() error {
		_, e := h.book.addAction(actionRow{Task: string(reply.TaskID), Command: string(command.CommandID), Principal: string(endpoint.PrincipalID),
			ProposalID: string(command.ProposalID), RequestDigest: requestDigest, Action: "open_editor", Request: string(intent), State: "launching"})
		return e
	})
	if err != nil {
		return reply, err
	}
	// Opening the configured interactive editor is the requested effect. There
	// is no shell command parsing and no provider-controlled executable.
	process := procspawn.Command(config.Executable, append(append([]string(nil), config.Arguments...), path)...)
	process.Dir = proposal.Snapshot.Repository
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
			reply.State = "uncertain"
		}
	}
	result, _ := json.Marshal(map[string]any{"editor_pid": pid, "path": path, "executable": config.Executable})
	err = h.book.with(func() error {
		a, e := h.book.actionByTask(string(reply.TaskID))
		if e == nil {
			h.book.setAction(a, reply.State, string(result), reply.Error)
		}
		return e
	})
	h.log.InfoContext(ctx, "review editor launch", "module", "review", "task_id", reply.TaskID, "proposal_id", proposal.ID, "config_revision", config.Revision, "pid", pid, "state", reply.State, "cause", reply.Error, "receipt_error", err, "settled_at", time.Now().UTC())
	return reply, err
}
