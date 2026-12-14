//go:build windows || darwin || linux

package shell

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// replayFailures is the run of failed replays of held latest state. A replay
// the shell refuses for a reason other than a renderer that is not active yet
// keeps the state held for the next main-frame load or activation
// (cefPageState.flushLocked), which may never come: a native refusal is not a
// transient anything waits out, so it is not a retried try. Every such
// refusal is one WARN with its error and the count of failed replays in a row
// (shell.cef.page.replay_failed, no will_retry), written at every level as
// the caller's ERROR it replaces was; its CEF dispatch line keeps its WARN too.
// The replay that next succeeds writes shell.cef.page.replay_recovered at
// every level. Guarded by cefPageState.mu.
type replayFailures struct {
	count int
	first string
}

func (r *replayFailures) failed(schema string, handle cef.Handle, message string, err error) {
	r.count++
	text := diag.ErrorText(err)
	if r.count == 1 {
		r.first = text
	}
	_, operationID := deferredCEFStateIdentity("event", message)
	diag.LogRetryWarn(nil, "shell.cef.page.replay_failed", seam.LogKeyModule, string(seam.ModuleShell),
		"schema", schema, "handle", handle, "op_id", operationID, "failed_replays", r.count,
		"error", text, "first_error", r.first, "decision", "held_for_next_load_or_activation",
		"effect", "the page may show stale state; the held state is replayed again only on the next page load or activation")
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
