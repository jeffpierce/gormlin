package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"os"
	"path/filepath"
	"time"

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
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	defer tx.Rollback()
	if err := h.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	var saved string
	err = tx.QueryRow(ctx, `SELECT request_digest,task_id,state,error FROM review_actions WHERE principal_id=? AND command_id=?`, string(endpoint.PrincipalID), string(command.CommandID)).Scan(&saved, &reply.TaskID, &reply.State, &reply.Error)
	if err == nil {
		if saved != requestDigest {
			return reply, errors.New("review: changed editor command replay")
		}
		return reply, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply, err
	}
	var encoded string
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT snapshot_json,revision FROM review_proposals WHERE proposal_id=? AND principal_id=?`, string(command.ProposalID), string(endpoint.PrincipalID)).Scan(&encoded, &revision); err != nil {
		return reply, err
	}
	proposal, err := decodeProposal(encoded)
	if err != nil {
		return reply, err
	}
	if command.Revision != revision || command.Digest != proposal.reviewDigest() {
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
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,created_at,updated_at) VALUES(?,?,?,?,?,'open_editor',?,'launching',?,?)`, string(reply.TaskID), string(command.CommandID), string(endpoint.PrincipalID), string(command.ProposalID), requestDigest, string(intent), now, now)
	if err == nil {
		err = tx.Commit()
	}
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
	settle, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, _ := json.Marshal(map[string]any{"editor_pid": pid, "path": path, "executable": config.Executable})
	tx, err = h.ledger.BeginWrite(settle)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	_, err = tx.Exec(settle, `UPDATE review_actions SET state=?,receipt_json=?,error=?,updated_at=? WHERE task_id=?`, reply.State, string(result), reply.Error, time.Now().UTC().Format(time.RFC3339Nano), string(reply.TaskID))
	if err == nil {
		err = tx.Commit()
	}
	h.log.InfoContext(settle, "review editor launch", "module", "review", "task_id", reply.TaskID, "proposal_id", proposal.ID, "config_revision", config.Revision, "pid", pid, "state", reply.State, "cause", reply.Error, "receipt_error", err)
	return reply, err
}
