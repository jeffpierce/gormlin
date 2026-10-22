package computeruse

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func Migration() ledger.Migration {
	return ledger.Migration{Version: 72, Name: "computer-use-sessions", SQL: []string{
		`CREATE TABLE computer_use_sessions(session_id TEXT PRIMARY KEY,state_json TEXT NOT NULL,status TEXT NOT NULL,updated_at TEXT NOT NULL)`,
		`CREATE TABLE computer_use_receipts(sequence INTEGER PRIMARY KEY AUTOINCREMENT,session_id TEXT NOT NULL,event TEXT NOT NULL,operation_id TEXT NOT NULL,tool_call_id TEXT NOT NULL,config_revision TEXT NOT NULL,action_count INTEGER NOT NULL,action TEXT NOT NULL,mode TEXT NOT NULL,window_id TEXT NOT NULL,element_id TEXT NOT NULL,cause TEXT NOT NULL,ok INTEGER NOT NULL,effect_possible INTEGER NOT NULL,duration_ms INTEGER NOT NULL,created_at TEXT NOT NULL)`,
		`CREATE INDEX computer_use_receipts_session ON computer_use_receipts(session_id,sequence)`,
	}}
}

// record never receives text, key names, screenshots or the UIA tree. State
// keeps the visible app/window title but no action argument or page body.
func (s *Service) record(event string, state State, out Response, elapsed time.Duration) error {
	return s.recordWithCleanup(event, state, out, elapsed, false)
}

func (s *Service) recordWithCleanup(event string, state State, out Response, elapsed time.Duration, clearCleanup bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO computer_use_sessions(session_id,state_json,status,updated_at) VALUES(?,?,?,?) ON CONFLICT(session_id) DO UPDATE SET state_json=excluded.state_json,status=excluded.status,updated_at=excluded.updated_at`, state.SessionID, string(data), state.Status, state.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO computer_use_receipts(session_id,event,operation_id,tool_call_id,config_revision,action_count,action,mode,window_id,element_id,cause,ok,effect_possible,duration_ms,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, state.SessionID, event, state.Owner.OperationID, state.ToolCallID, state.Owner.ConfigRevision, state.ActionCount, state.Action, state.Mode, state.WindowID, state.ElementID, out.Cause, out.OK, out.EffectPossible, elapsed.Milliseconds(), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	if clearCleanup {
		if _, err = tx.Exec(ctx, `DELETE FROM computer_use_cleanup_intents WHERE session_id=?`, state.SessionID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	foregroundID := ""
	if out.ForegroundWindow != nil {
		foregroundID = out.ForegroundWindow.ID
	}
	s.log.Info("computer use receipt", "module", "computer", "receipt", true, "event", event, "session_id", state.SessionID, "operation_id", state.Owner.OperationID, "tool_call_id", state.ToolCallID, "config_revision", state.Owner.ConfigRevision, "generation", state.Generation, "action_count", state.ActionCount, "action", state.Action, "mode", state.Mode, "window_id", state.WindowID, "foreground_window_id", foregroundID, "element_id", state.ElementID, "status", state.Status, "cause", out.Cause, "effect_possible", out.EffectPossible, "duration_ms", elapsed.Milliseconds())
	return nil
}

func (s *Service) recoverInterrupted() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var maxGeneration uint64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(CAST(json_extract(state_json,'$.generation') AS INTEGER)),0) FROM computer_use_sessions`).Scan(&maxGeneration); err != nil {
		tx.Close()
		return err
	}
	rows, err := tx.Query(ctx, `SELECT s.state_json,COALESCE(c.request_json,'') FROM computer_use_sessions s
		LEFT JOIN computer_use_cleanup_intents c ON c.session_id=s.session_id
		WHERE s.status IN ('active','stopping') OR c.session_id IS NOT NULL
		ORDER BY CAST(json_extract(s.state_json,'$.generation') AS INTEGER)`)
	if err != nil {
		tx.Close()
		return err
	}
	type interrupted struct {
		state State
		raw   string
	}
	var pending []interrupted
	for rows.Next() {
		var raw, cleanupRaw string
		var state State
		if err = rows.Scan(&raw, &cleanupRaw); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(raw), &state); err != nil {
			break
		}
		pending = append(pending, interrupted{state: state, raw: cleanupRaw})
	}
	rowErr := rows.Err()
	rows.Close()
	tx.Close()
	if err != nil {
		return err
	}
	if rowErr != nil {
		return rowErr
	}
	s.mu.Lock()
	s.state.Generation = maxGeneration
	latest := s.state
	s.mu.Unlock()
	var unresolved State
	for _, prior := range pending {
		state := prior.state
		out := Response{OK: true}
		clearCleanup := false
		if prior.raw != "" {
			recipe, recipeErr := decodeCleanupRecipe(prior.raw)
			if recipeErr == nil {
				var cleanupErr error
				out, cleanupErr = s.backend.Execute(ctx, recipe)
				clearCleanup = cleanupErr == nil && out.OK && !out.CleanupUnconfirmed
				if cleanupErr != nil {
					out = Response{Cause: "restart_cleanup_unconfirmed", EffectPossible: true}
				}
			} else {
				out = Response{Cause: "cleanup_intent_unconfirmed"}
			}
			if !clearCleanup {
				state.Status = "failed"
				state.Reason = "restart_cleanup_unconfirmed"
				s.mu.Lock()
				if recipeErr == nil {
					original := Request{Action: recipe.ReleaseAction, Key: recipe.Key, Text: recipe.Text, Button: recipe.Button}
					s.pendingInput = &original
				}
				s.inputUncertain = true
				s.state = state
				s.mu.Unlock()
			}
		}
		if clearCleanup || prior.raw == "" {
			state.Status = "stopped"
			state.Reason = "host_restart_interrupted"
		} else {
			state.Status = "failed"
			state.Reason = "restart_cleanup_unconfirmed"
		}
		state.CanStop = false
		state.UpdatedAt = time.Now().UTC()
		if state.Status == "failed" {
			unresolved = state
		}
		if err = s.recordWithCleanup("restart_interrupted", state, out, 0, clearCleanup); err != nil {
			return err
		}
		latest = state
	}
	s.mu.Lock()
	s.state = latest
	s.state.Generation = maxGeneration
	if unresolved.SessionID != "" {
		s.state = unresolved
		s.state.Generation = maxGeneration
	}
	s.mu.Unlock()
	return nil
}
