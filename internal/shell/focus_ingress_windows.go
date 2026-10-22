//go:build windows

package shell

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArmCEFIngressTrace starts a bounded read-only trace for a trusted DOM
// composer observation while the native shell is foreground.
func (s *Shell) ArmCEFIngressTrace(ctx context.Context, observationID string, snapshot FocusSnapshot) {
	if snapshot.Foreground != "true" {
		slog.Debug("shell focus ingress trace skipped", seam.LogKeyModule, string(seam.ModuleShell),
			"trace_id", observationID, "reason", "shell_not_foreground")
		return
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.host == nil || a.shellHandle == 0 {
		slog.Debug("shell focus ingress trace skipped", seam.LogKeyModule, string(seam.ModuleShell),
			"trace_id", observationID, "reason", "shell_cef_unavailable")
		return
	}
	focus, err := a.host.ArmFocusIngressTrace(ctx, a.shellHandle, observationID, slog.Default())
	if err != nil {
		slog.Debug("shell focus ingress trace skipped", seam.LogKeyModule, string(seam.ModuleShell),
			"trace_id", observationID, "cause_type", fmt.Sprintf("%T", err))
		return
	}
	slog.Debug("shell focus ingress trace armed", seam.LogKeyModule, string(seam.ModuleShell),
		"trace_id", observationID, "foreground", snapshot.Foreground,
		"focused_hwnd_class", snapshot.FocusedWindow, "content_focused", snapshot.ContentFocused,
		"shell_view_focused", focus)
}
