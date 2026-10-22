package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	holdOpen     = "open"
	holdRuled    = "ruled"
	holdReleased = "released"
	holdCancel   = "cancel_requested"
)

type holdTarget struct {
	run, task, attempt, origin, operation, principal, standing string
	child                                                      seam.ConversationCoordinate
	config                                                     uint64
}

type holdRequestEnvelope struct {
	Identity seam.DAGWorkerIdentity `json:"identity"`
	Request  seam.DAGHoldRequest    `json:"request"`
}

func validateHoldRequest(r seam.DAGHoldRequest) error {
	if !validHoldText(r.Question, 4096, true) || !validHoldText(r.Evidence, 8192, false) {
		return invalid("hold_request_bounds", "The operator question or evidence is invalid.")
	}
	if r.Proposal != nil {
		if r.Proposal.ProposalID != "" || !validHoldText(r.Proposal.Summary, 512, true) || !validHoldText(r.Proposal.Resolution, 8192, true) {
			return invalid("hold_proposal_bounds", "The operator proposal is invalid.")
		}
	}
	return nil
}
func validHoldText(v string, max int, required bool) bool {
	return (!required || strings.TrimSpace(v) != "") && utf8.ValidString(v) && len([]byte(v)) <= max
}
func validHoldID(v seam.OpaqueID) bool {
	return v != "" && utf8.ValidString(string(v)) && len(string(v)) <= 512
}

func (s *Store) resolveHoldTarget(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, id seam.DAGWorkerIdentity) (holdTarget, error) {
	if id.ToolCallID == "" {
		return holdTarget{}, invalid("worker_identity", "The parked worker identity is incomplete.")
	}
	target, err := s.qualifyWorkerTarget(ctx, q, id)
	if err != nil {
		return holdTarget{}, err
	}
	// The generic reader intentionally does not know about parked tool calls or
	// liveness. This wrapper retains both hold-specific requirements.
	return holdTarget{
		run: string(target.RunID), task: string(target.TaskID), attempt: string(target.AttemptID),
		origin: string(target.WorkOriginID), operation: string(target.OperationID), principal: string(target.PrincipalID),
		standing: string(target.StandingAgentID), config: target.ConfigRevision, child: target.Child,
	}, nil
}

func sameWorkerOrigin(a, b seam.AcceptedOrigin) bool {
	if a.Kind != b.Kind || a.AttachmentID != b.AttachmentID || a.AttachmentRevision != b.AttachmentRevision || a.ConversationID != b.ConversationID || a.Work == nil || b.Work == nil {
		return false
	}
	return a.Work.WorkOriginID == b.Work.WorkOriginID && a.Work.OriginOperationID == b.Work.OriginOperationID && a.Work.InvocationID == b.Work.InvocationID && a.Work.Producer == b.Work.Producer
}

func holdRequestDigest(id seam.DAGWorkerIdentity, r seam.DAGHoldRequest) (string, []byte, error) {
	return digest(holdRequestEnvelope{Identity: id, Request: r})
}
func workerWaiting(s *Store, op seam.OpaqueID, call string) bool {
	return s != nil && s.workerWaiting != nil && s.workerWaiting(op, call)
}

func (s *Store) BeginHold(ctx context.Context, id seam.DAGWorkerIdentity, request seam.DAGHoldRequest) (seam.DAGHoldSnapshot, error) {
	if err := validateHoldRequest(request); err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	d, _, err := holdRequestDigest(id, request)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	defer tx.Rollback()
	var existing, savedDigest, savedJSON string
	err = tx.QueryRow(ctx, `SELECT hold_id,request_digest,proposal_json FROM dag_holds WHERE operation_id=? AND tool_call_id=?`, string(id.OperationID), id.ToolCallID).Scan(&existing, &savedDigest, &savedJSON)
	if err == nil {
		if savedDigest != d {
			return seam.DAGHoldSnapshot{}, conflict("hold_changed", "This parked call already has a different hold request.")
		}
		var principal string
		if err = tx.QueryRow(ctx, "SELECT principal_id FROM dag_holds WHERE hold_id=?", existing).Scan(&principal); err != nil {
			return seam.DAGHoldSnapshot{}, err
		}
		if !holdActorMatches(ctx, tx, seam.OpaqueID(existing), id) {
			return seam.DAGHoldSnapshot{}, invalid("hold_actor", "The worker identity does not own this hold.")
		}
		rows, _, _, readErr := s.readHoldRows(ctx, tx, principal, "", 0, 1, true, seam.OpaqueID(existing))
		if readErr != nil {
			return seam.DAGHoldSnapshot{}, readErr
		}
		if len(rows) != 1 {
			return seam.DAGHoldSnapshot{}, invalid("hold_projection_missing", "The saved hold could not be projected.")
		}
		if err = tx.Commit(); err != nil {
			return seam.DAGHoldSnapshot{}, err
		}
		return rows[0], nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.DAGHoldSnapshot{}, err
	}
	if !workerWaiting(s, id.OperationID, id.ToolCallID) {
		return seam.DAGHoldSnapshot{}, held("worker_not_waiting", "The operator wait is not active for this call.")
	}
	target, err := s.resolveHoldTarget(ctx, tx, id)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	proposalJSON := ""
	if request.Proposal != nil {
		proposal := *request.Proposal
		proposal.ProposalID = seam.NewOpaqueID()
		request.Proposal = &proposal
		b, _ := json.Marshal(&proposal)
		proposalJSON = string(b)
	}
	childJSON, _ := json.Marshal(target.child)
	holdID := seam.NewOpaqueID()
	created := now()
	var seq int64
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM dag_holds").Scan(&seq); err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO dag_holds(hold_id,sequence,run_id,task_id,attempt_id,work_origin_id,operation_id,tool_call_id,principal_id,standing_agent_id,config_revision,child_json,question,evidence,proposal_json,request_digest,state,generation,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(holdID), seq, target.run, target.task, target.attempt, target.origin, target.operation, id.ToolCallID, target.principal, target.standing, target.config, string(childJSON), request.Question, request.Evidence, proposalJSON, d, holdOpen, 1, created, created)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	_, err = s.bump(ctx, tx)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE dag_runs SET revision=revision+1 WHERE run_id=?`, target.run); err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	if err = s.appendLog(ctx, tx, seam.OpaqueID(target.run), "worker_hold_open", target.task, target.attempt, "operator_wait"); err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	rows, _, _, readErr := s.readHoldRows(ctx, tx, target.principal, "", 0, 1, true, holdID)
	if readErr != nil {
		return seam.DAGHoldSnapshot{}, readErr
	}
	if len(rows) != 1 {
		return seam.DAGHoldSnapshot{}, invalid("hold_projection_missing", "The committed hold could not be projected.")
	}
	if err = tx.Commit(); err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	return rows[0], nil
}
