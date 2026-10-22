package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Error is the redacted, stable error shape for the repository boundary.
type Error struct {
	Code    seam.Code
	Message string
	cause   error
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func (e *Error) JobErrorCode() seam.Code { return e.Code }

func (e *Error) Error() string {
	if e == nil {
		return string(seam.CodeJobInvalid)
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

func jobErr(code seam.Code, message string) error { return &Error{Code: code, Message: message} }

func validTarget(t seam.JobTarget) bool { return t.JobID != "" && t.JobAttemptID != "" }

func validateIntent(in seam.JobStartIntent) error {
	p := in.Producer
	if p.PrincipalID == "" || p.HostID == "" || p.OperationID == "" || p.ToolCallID == "" {
		return jobErr(seam.CodeJobInvalid, "job producer identity is incomplete")
	}
	if strings.TrimSpace(in.RequestDigest) == "" {
		return jobErr(seam.CodeJobInvalid, "job request digest is required")
	}
	commandJSON, err := json.Marshal(in.Command)
	if err != nil || len(commandJSON) > seam.JobMaxCommandBytes {
		return jobErr(seam.CodeJobInvalid, "job command exceeds the bounded content limit")
	}
	return nil
}

func validateTarget(t seam.JobTarget) error {
	if !validTarget(t) {
		return jobErr(seam.CodeJobInvalid, "job target is incomplete")
	}
	return nil
}

func replayKey(p seam.JobProducer) string {
	return string(p.PrincipalID) + "\x00" + string(p.OperationID) + "\x00" + string(p.ToolCallID)
}

func producerDigest(p seam.JobProducer) string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type cancelSemantics struct {
	Target           seam.JobTarget `json:"target"`
	ExpectedRevision int64          `json:"expected_revision"`
	PrincipalID      seam.OpaqueID  `json:"principal_id"`
	HostID           seam.OpaqueID  `json:"host_id"`
	OperationID      seam.OpaqueID  `json:"operation_id"`
	ToolCallID       seam.OpaqueID  `json:"tool_call_id"`
}

func cancelKey(c seam.JobCancelCommand) (string, error) {
	s := cancelSemantics{
		Target: c.JobTarget, ExpectedRevision: c.ExpectedRevision,
		PrincipalID: c.Actor.Endpoint.PrincipalID, HostID: c.Actor.Endpoint.HostID,
		OperationID: c.Actor.OperationID, ToolCallID: c.Actor.ToolCallID,
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func validateCancel(c seam.JobCancelCommand) error {
	if err := validateTarget(c.JobTarget); err != nil {
		return err
	}
	if c.CommandID == "" || c.ExpectedRevision < 0 {
		return jobErr(seam.CodeJobInvalid, "cancel command identity or revision is invalid")
	}
	if c.Actor.Endpoint.PrincipalID == "" || c.Actor.Endpoint.HostID == "" {
		return jobErr(seam.CodeJobInvalid, "cancel actor identity is incomplete")
	}
	return nil
}

func sameOwner(a, b seam.HostProcessIdentity) bool {
	return a.MachineID == b.MachineID && a.PID == b.PID && a.CreationToken == b.CreationToken
}

func validOutcome(o seam.JobOutcome) bool {
	return o == seam.JobSucceeded || o == seam.JobFailed || o == seam.JobCancelled || o == seam.JobInterrupted
}

func validActionState(s seam.JobActionState) bool {
	return s == seam.JobActionAdmitted || s == seam.JobActionRequested || s == seam.JobActionStopped ||
		s == seam.JobActionCompleted || s == seam.JobActionFailed || s == seam.JobActionUncertain ||
		s == seam.JobActionDetached || s == seam.JobActionCompletedBeforeDetach
}

func actionFinal(s seam.JobActionState) bool {
	return s == seam.JobActionStopped || s == seam.JobActionCompleted || s == seam.JobActionFailed || s == seam.JobActionUncertain || s == seam.JobActionDetached || s == seam.JobActionCompletedBeforeDetach
}

func actionTransition(from, to seam.JobActionState) bool {
	if from == to {
		return true
	}
	switch from {
	case seam.JobActionAdmitted:
		return to == seam.JobActionRequested || actionFinal(to)
	case seam.JobActionRequested:
		return actionFinal(to)
	default:
		return false
	}
}

func now() time.Time { return time.Now().UTC() }

func encode(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func decode(raw string, dst any) error { return json.Unmarshal([]byte(raw), dst) }

func safeDBError(op string, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Code: seam.CodeJobInvalid, Message: op + " failed", cause: err}
}
