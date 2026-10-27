package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func validateCancel(c seam.JobCancelCommand) error {
	if err := validateTarget(c.JobTarget); err != nil {
		return err
	}
	if c.CommandID == "" {
		return jobErr(seam.CodeJobInvalid, "cancel command identity is invalid")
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

// stableFenceID is the command ID of a foreground lifetime fence, so the same
// waiter and reason always replay the same action.
func stableFenceID(target seam.JobWaiterIdentity, reason string) seam.OpaqueID {
	h := sha256.Sum256([]byte(string(target.WaiterID) + "\x00" + reason))
	return seam.OpaqueID(hex.EncodeToString(h[:16]))
}
