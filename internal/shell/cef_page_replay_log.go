//go:build windows || darwin || linux

package shell

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// replayFailures is the run of failed replays of held latest state. A replay
// the shell refuses for a reason other than a renderer that is not active yet
// keeps the state held, and the next main-frame load or activation replays it
// again (cefPageState.flushLocked): retried work, so its caller logs nothing
// for it and this owner writes the lines. The first failure of a run is its
// one WARN, naming that failure; each later one is a retried try, INFO with
// will_retry=true; the replay that next succeeds writes
// shell.cef.page.replay_recovered. All three are written at every level, so a
// floor above WARN keeps the summary with the details. The CEF dispatch line
// of each failed replay is a retried try too (diag.WithRetry). Guarded by
// cefPageState.mu.
type replayFailures struct {
	count int
	first string
}

func (r *replayFailures) failed(schema string, handle cef.Handle, message string, err error) {
	r.count++
	text := diag.ErrorText(err)
	_, operationID := deferredCEFStateIdentity("event", message)
	args := []any{seam.LogKeyModule, string(seam.ModuleShell), "schema", schema, "handle", handle,
		"op_id", operationID, "failed_replays", r.count, "error", text, "decision", "held_for_next_replay"}
	if r.count == 1 {
		r.first = text
		diag.LogRetryWarn(nil, "shell.cef.page.replay_failed", append(args, diag.KeyWillRetry, true,
			"effect", "the page may show stale state; the held state is replayed again on the next page load or activation")...)
		return
	}
	diag.LogRetried(nil, "shell.cef.page.replay_failed", append(args, "first_error", r.first)...)
}

func (r *replayFailures) recovered(handle cef.Handle) {
	if r.count == 0 {
		return
	}
	diag.LogDurable(nil, "shell.cef.page.replay_recovered", seam.LogKeyModule, string(seam.ModuleShell),
		"handle", handle, "receipt", true, "failed_replays", r.count, "first_error", r.first,
		"decision", "replayed")
	r.count, r.first = 0, ""
}
