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

// identityReason names why the root identity could not be established: the
// observer's reason when it gave one, else the raw observed state. Characters
// outside [a-z0-9_] are replaced and the value is bounded to 64 bytes.
func identityReason(o seam.HostProcessObservation) string {
	value := o.Reason
	if value == "" {
		value = o.State
	}
	out := make([]byte, 0, len(value))
	for i := 0; i < len(value) && i < 64; i++ {
		char := value[i]
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '_' {
			char = '_'
		}
		out = append(out, char)
	}
	return string(out)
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
