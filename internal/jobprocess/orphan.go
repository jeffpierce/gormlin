package jobprocess

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type OrphanError struct {
	Reason string
	Cause  error
}

func (e *OrphanError) Error() string {
	if e == nil {
		return "orphan process unresolved"
	}
	return "orphan process " + e.Reason
}

func (e *OrphanError) Unwrap() error { return e.Cause }
func (e *OrphanError) OrphanRecoveryReason() string {
	if e == nil {
		return "orphan_process_unresolved"
	}
	return e.Reason
}

func safeReason(reason string) string {
	if reason == "" {
		return "unknown"
	}
	for _, char := range reason {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '_' {
			return "unknown"
		}
	}
	return reason
}

func validProcessIdentity(id seam.HostProcessIdentity) bool {
	return id.MachineID != "" && id.PID > 0 && id.CreationToken != ""
}

func contextCause(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}
