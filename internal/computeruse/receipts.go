package computeruse

import (
	"time"
)

// record never receives text, key names, screenshots or the UIA tree. State
// keeps the visible app/window title but no action argument or page body.
// Sessions live in this process only; the log line is the record.
func (s *Service) record(event string, state State, out Response, elapsed time.Duration) error {
	return s.recordWithCleanup(event, state, out, elapsed, false)
}

func (s *Service) recordWithCleanup(event string, state State, out Response, elapsed time.Duration, clearCleanup bool) error {
	if clearCleanup {
		s.mu.Lock()
		delete(s.cleanups, state.SessionID)
		s.mu.Unlock()
	}
	foregroundID := ""
	if out.ForegroundWindow != nil {
		foregroundID = out.ForegroundWindow.ID
	}
	s.log.Info("computer use receipt", "module", "computer", "event", event, "session_id", state.SessionID, "operation_id", state.Owner.OperationID, "tool_call_id", state.ToolCallID, "config_revision", state.Owner.ConfigRevision, "generation", state.Generation, "action_count", state.ActionCount, "action", state.Action, "mode", state.Mode, "window_id", state.WindowID, "foreground_window_id", foregroundID, "element_id", state.ElementID, "status", state.Status, "cause", out.Cause, "effect_possible", out.EffectPossible, "clear_cleanup", clearCleanup, "duration_ms", elapsed.Milliseconds())
	return nil
}

// recoverInterrupted has nothing to recover: sessions, cleanup intents and
// held input live in this process and end with it.
func (s *Service) recoverInterrupted() error { return nil }
