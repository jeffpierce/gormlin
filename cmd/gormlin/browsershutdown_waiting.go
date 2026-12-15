package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// logCloseWaiting records what one close attempt was still waiting for when its
// observation budget ran out. The budget is not a quit decision and the caller
// tries again; without this line a close that never finishes leaves no record
// of which owner held it (gormlin_bugs:389: eight silent 5 s attempts).
func (b *browserWiring) logCloseWaiting(a *cef.ShutdownAttempt, native cef.ShutdownObservation, preparation *browserClosePreparation, join *browserWriterJoin, cause error) {
	waitingOn := "native_shutdown"
	args := []any{"module", "browser", "receipt", true, "attempt", a.Identity().String(),
		"native_phase", string(native.Phase), "non_shell_closed", native.NonShellClosed, "shell_permitted", native.ShellPermitted,
		"native_call_entered", native.NativeCallEntered, "native_returned", native.NativeReturned,
		"pending_creations", native.PendingCreations, "live_browsers", native.LiveBrowsers, "native_windows", native.NativeWindows}
	// What the browser surface shows while this waits ("Input ownership is
	// changing." is state transition): logged so the banner can be checked
	// against the owner that is really holding the close.
	owner := b.ownerSnapshot()
	args = append(args, "input_owner_state", owner.State, "input_owner_cause", owner.Cause, "input_owner_revision", owner.Revision)
	if !native.NonShellClosed {
		waitingOn = "pages_and_popup_windows"
		if native.WaitingBrowserID != 0 {
			waitingOn = "browser_close_request"
			if native.WaitingClosing {
				waitingOn = "browser_before_close"
			}
			args = append(args, "waiting_browser_id", native.WaitingBrowserID, "waiting_handle", native.WaitingHandle,
				"waiting_context_kind", native.WaitingKind, "close_requested", native.WaitingClosing)
		}
	}
	if preparation != nil {
		prepared, _ := preparation.Observe()
		args = append(args, "preparation_ready", prepared.Ready, "session_revision_wanted", uint64(prepared.SessionRevision),
			"secure_session", prepared.SecureGeneration.Valid(), "preparation_error", errorText(prepared.Error))
		if native.NonShellClosed && !prepared.Ready {
			waitingOn = "secure_session_start_or_tab_creation"
		}
	}
	if join != nil {
		joined, _ := join.Observe()
		args = append(args, "writers_ready", joined.Ready, "writers_retired", joined.Retired,
			"session_saved", joined.OrdinaryReady, "session_revision_saved", uint64(joined.Ordinary.PersistedRevision),
			"secure_policy_settled", joined.SecurePolicySettled, "secure_native_pending", joined.Native == cef.NativePending,
			"writers_error", errorText(joined.Error))
		switch {
		case !native.NonShellClosed:
		case !joined.OrdinaryReady:
			waitingOn = "browser_session_save"
		case !joined.SecurePolicySettled:
			waitingOn = "secure_session_policy"
		case joined.Native == cef.NativePending:
			waitingOn = "secure_session_native_retirement"
		case !native.ShellPermitted:
			waitingOn = "shell_close_permit"
		}
	} else {
		args = append(args, "writers_joined", false)
	}
	args = append(args, "waiting_on", waitingOn, "cause", errorText(cause),
		"effect", "application still open; the close is tried again and every owner is kept")
	b.log.Warn("browser close still waiting", args...)
}
