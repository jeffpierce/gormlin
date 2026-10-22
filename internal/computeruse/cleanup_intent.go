package computeruse

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func CleanupIntentMigration() ledger.Migration {
	return ledger.Migration{Version: 73, Name: "computer-use-cleanup-intents", SQL: []string{
		`CREATE TABLE computer_use_cleanup_intents(session_id TEXT PRIMARY KEY,request_json TEXT NOT NULL,prepared_at TEXT NOT NULL)`,
		`INSERT INTO computer_use_cleanup_intents(session_id,request_json,prepared_at)
			SELECT session_id,'{"action":"release_input","release_action":"legacy_unknown"}',updated_at
			FROM computer_use_sessions WHERE status IN ('active','stopping')
			AND json_extract(state_json,'$.action') IN ('key','type_text','click','double_click','right_click','drag')`,
	}}
}

func cleanupRecipe(req Request) (Request, error) {
	if !mayHoldInput(req.Action) {
		return Request{}, errors.New("cleanup_intent_action_invalid")
	}
	button := req.Button
	if button == "" {
		button = "left"
	}
	if req.Action == "right_click" {
		button = "right"
	}
	recipe := Request{Action: "release_input", ReleaseAction: req.Action, Key: req.Key, Button: button, Text: req.Text}
	original := Request{Action: recipe.ReleaseAction, Key: recipe.Key, Button: recipe.Button, Text: recipe.Text}
	if ValidateRequest(original) != nil || recipe.ReleaseAction == "key" && recipe.Key == "" {
		return Request{}, errors.New("cleanup_intent_recipe_incomplete")
	}
	return recipe, nil
}

func validCleanupRecipe(req Request) bool {
	if req.Action != "release_input" {
		return false
	}
	_, err := cleanupRecipe(Request{Action: req.ReleaseAction, Key: req.Key, Button: req.Button, Text: req.Text})
	return err == nil
}

func decodeCleanupRecipe(raw string) (Request, error) {
	var recipe Request
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&recipe); err != nil {
		return Request{}, errors.New("cleanup_intent_invalid")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) || !validCleanupRecipe(recipe) {
		return Request{}, errors.New("cleanup_intent_invalid")
	}
	return recipe, nil
}

func (s *Service) prepareCleanup(state State, req Request) error {
	recipe, err := cleanupRecipe(req)
	if err != nil || state.SessionID == "" {
		return errors.New("cleanup_intent_unavailable")
	}
	raw, err := json.Marshal(recipe)
	if err != nil {
		return errors.New("cleanup_intent_unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return errors.New("cleanup_intent_unavailable")
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO computer_use_cleanup_intents(session_id,request_json,prepared_at) VALUES(?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET request_json=excluded.request_json,prepared_at=excluded.prepared_at`,
		state.SessionID, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return errors.New("cleanup_intent_unavailable")
	}
	if err = tx.Commit(); err != nil {
		return errors.New("cleanup_intent_unavailable")
	}
	s.mu.Lock()
	original := req
	s.pendingInput = &original
	s.mu.Unlock()
	return nil
}

func (s *Service) loadCleanupIntent(ctx context.Context, sessionID string) (Request, bool, error) {
	var raw string
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Request{}, false, errors.New("cleanup_intent_unavailable")
	}
	err = tx.QueryRow(ctx, `SELECT request_json FROM computer_use_cleanup_intents WHERE session_id=?`, sessionID).Scan(&raw)
	tx.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, false, nil
	}
	if err != nil {
		return Request{}, false, errors.New("cleanup_intent_unavailable")
	}
	recipe, err := decodeCleanupRecipe(raw)
	if err != nil {
		return Request{}, true, err
	}
	return recipe, true, nil
}
