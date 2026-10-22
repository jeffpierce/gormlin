package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

const workExecutionEnrollAction = "work-execution-enroll"

func executionEnrollDigest(c seam.WorkExecutionEnroll) (string, []byte, error) {
	if !boundedIdentity(string(c.WorkOriginID), 512) || c.ProducerRevision <= 0 || c.ExpectedConfigRevision == 0 || c.ExpectedConfigRevision > uint64(^uint64(0)>>1) {
		return "", nil, admissionProtocol("execution_shape", "The enrollment coordinates are invalid.")
	}
	body, err := json.Marshal(struct {
		Action  string                   `json:"action"`
		Command seam.WorkExecutionEnroll `json:"command"`
	}{workExecutionEnrollAction, c})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", nil, admissionProtocol("execution_bounds", "The enrollment exceeds its bound.")
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}
func executionPlanDigest(c seam.WorkDispatchCommand) (string, []byte, error) {
	for _, id := range []seam.OpaqueID{c.CommandID, c.WorkOriginID, c.Target.ConversationID, c.Target.StandingAgentID, c.Target.HeadID} {
		if !boundedIdentity(string(id), 512) {
			return "", nil, admissionProtocol("execution_plan_identity", "The plan identity is invalid.")
		}
	}
	if c.ProducerRevision <= 0 || c.ExpectedConfigRevision == 0 || c.ExpectedConfigRevision > uint64(^uint64(0)>>1) || c.Target.Generation < 0 {
		return "", nil, admissionProtocol("execution_plan_shape", "The plan coordinates are invalid.")
	}
	body, err := json.Marshal(struct {
		Action  string                   `json:"action"`
		Command seam.WorkDispatchCommand `json:"command"`
	}{workDispatchAction, c})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", nil, admissionProtocol("execution_plan_bounds", "The plan exceeds its bound.")
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}
func isWorkInvocationMissing(err error) bool {
	var t seam.TypedError
	return errors.As(err, &t) && t.UnderlyingCause.Type == "work_invocation_missing"
}
func (s *Store) readExecutionEnrollment(ctx context.Context, q catalogReader, key string, origin seam.OpaqueID) (out seam.WorkExecutionEnrollment, err error) {
	var producerRaw, targetRaw, commandRaw, created string
	err = q.QueryRow(ctx, `SELECT sequence,producer_json,origin_kind,target_json,command_json,request_digest,created_at FROM work_execution_enrollments WHERE work_origin_id=? AND producer_key=?`, origin, key).Scan(&out.Sequence, &producerRaw, &out.OriginKind, &targetRaw, &commandRaw, &out.RequestDigest, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("execution_enrollment_missing")
	}
	if err != nil {
		return out, err
	}
	if len(producerRaw) > maxJournalPayload || len(targetRaw) > maxJournalPayload || len(commandRaw) > maxJournalPayload || len(producerRaw)+len(targetRaw)+len(commandRaw) > 16<<20 {
		return out, admissionProtocol("execution_bounds", "The enrollment exceeds its read bound.")
	}
	var wrap struct {
		Action  string                   `json:"action"`
		Command seam.WorkExecutionEnroll `json:"command"`
	}
	if json.Unmarshal([]byte(producerRaw), &out.Producer) != nil || json.Unmarshal([]byte(targetRaw), &out.Target) != nil || json.Unmarshal([]byte(commandRaw), &wrap) != nil || wrap.Action != workExecutionEnrollAction {
		return out, admissionProtocol("execution_corrupt", "The enrollment cannot be decoded.")
	}
	out.Command = wrap.Command
	out.SchemaVersion = seam.WorkExecutionSchema
	digest, canonical, e := executionEnrollDigest(out.Command)
	savedKey, keyErr := producerKey(out.Producer)
	out.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if e != nil || keyErr != nil || err != nil || out.CreatedAt.IsZero() || out.Sequence <= 0 || !validProducerIdentity(out.Producer) || savedKey != key || out.Command.WorkOriginID != origin || digest != out.RequestDigest || string(canonical) != commandRaw {
		return out, admissionProtocol("execution_association", "The saved enrollment is inconsistent.")
	}
	actual, e := loadOriginForIdentityTx(ctx, q, out.Producer, origin)
	if e != nil {
		return out, e
	}
	var revision int64
	if e = q.QueryRow(ctx, "SELECT producer_revision FROM work_origins WHERE work_origin_id=?", origin).Scan(&revision); e != nil {
		return out, e
	}
	if actual.kind != out.OriginKind || actual.target != out.Target || revision != out.Command.ProducerRevision || (actual.kind == "child") != (out.Command.ParentBinding != nil || out.Command.ParentRouteModel != nil) {
		return out, admissionProtocol("execution_origin_association", "The enrollment differs from its saved origin.")
	}
	return out, nil
}
func readExecutionPlan(ctx context.Context, q catalogReader, origin seam.OpaqueID) (*seam.WorkDispatchCommand, int64, error) {
	var id, raw, digest, created string
	var previous sql.NullString
	var seq int64
	err := q.QueryRow(ctx, `SELECT command_id,sequence,previous_command_id,command_json,request_digest,created_at FROM work_execution_plans WHERE work_origin_id=? ORDER BY sequence DESC LIMIT 1`, origin).Scan(&id, &seq, &previous, &raw, &digest, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if len(raw) > maxJournalPayload {
		return nil, 0, admissionProtocol("execution_plan_bounds", "The plan exceeds its read bound.")
	}
	var wrap struct {
		Action  string                   `json:"action"`
		Command seam.WorkDispatchCommand `json:"command"`
	}
	if json.Unmarshal([]byte(raw), &wrap) != nil || wrap.Action != workDispatchAction {
		return nil, 0, admissionProtocol("execution_plan_corrupt", "The saved plan is invalid.")
	}
	cmd := wrap.Command
	actual, body, e := executionPlanDigest(cmd)
	stamp, timeErr := time.Parse(time.RFC3339Nano, created)
	if e != nil || timeErr != nil || stamp.IsZero() || seq <= 0 || cmd.CommandID != seam.OpaqueID(id) || cmd.WorkOriginID != origin || digest != actual || string(body) != raw || (seq == 1 && previous.Valid) || (seq > 1 && !previous.Valid) {
		return nil, 0, admissionProtocol("execution_plan_association", "The saved plan identity is inconsistent.")
	}
	if seq > 1 {
		var priorOrigin string
		var priorSeq int64
		if err = q.QueryRow(ctx, "SELECT work_origin_id,sequence FROM work_execution_plans WHERE command_id=?", previous.String).Scan(&priorOrigin, &priorSeq); err != nil {
			return nil, 0, err
		}
		if priorOrigin != string(origin) || priorSeq != seq-1 {
			return nil, 0, admissionProtocol("execution_plan_chain", "The prior plan association is invalid.")
		}
	}
	return &cmd, seq, nil
}
func (s *Store) checkedExecutionDecision(ctx context.Context, q catalogReader, p *WorkProducer, plan *seam.WorkDispatchCommand) (*seam.WorkAdmissionDecision, error) {
	if plan == nil {
		return nil, nil
	}
	digest, err := workDispatchDigest(*plan)
	if err != nil {
		return nil, err
	}
	return (&WorkDispatch{store: s, producer: p, command: *plan, digest: digest}).checkedDecision(ctx, q)
}
