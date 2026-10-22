//go:build darwin || linux

package shell

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArmCEFIngressTrace is intentionally unsupported on Darwin until a native
// keyboard ingress observation with equivalent privacy guarantees exists.
func (s *Shell) ArmCEFIngressTrace(_ context.Context, observationID string, _ FocusSnapshot) {
	slog.Debug("shell focus ingress trace skipped", seam.LogKeyModule, string(seam.ModuleShell),
		"trace_id", observationID, "reason", "unsupported_platform")
}
