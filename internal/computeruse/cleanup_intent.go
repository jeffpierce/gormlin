package computeruse

import (
	"context"
	"errors"
)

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
	recipe := Request{RecoveryID: req.RecoveryID, Action: "release_input", ReleaseAction: req.Action, Key: req.Key, Button: button, Text: req.Text}
	original := Request{Action: recipe.ReleaseAction, Key: recipe.Key, Button: recipe.Button, Text: recipe.Text}
	if ValidateRequest(original) != nil || recipe.ReleaseAction == "key" && recipe.Key == "" {
		return Request{}, errors.New("cleanup_intent_recipe_incomplete")
	}
	return recipe, nil
}

// prepareCleanup remembers, in this process, how to release the input a
// request may leave held until the session stops or the release is confirmed.
func (s *Service) prepareCleanup(state State, req Request) error {
	recipe, err := cleanupRecipe(req)
	if err != nil || state.SessionID == "" {
		s.log.Warn("computer use cleanup intent unavailable", "effect", "action_refused", "module", "computer", "session_id", state.SessionID, "action", req.Action, "cause", err)
		return errors.New("cleanup_intent_unavailable")
	}
	s.mu.Lock()
	if s.cleanups == nil {
		s.cleanups = map[string]Request{}
	}
	s.cleanups[state.SessionID] = recipe
	original := req
	s.pendingInput = &original
	s.mu.Unlock()
	return nil
}

func (s *Service) loadCleanupIntent(_ context.Context, sessionID string) (Request, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recipe, ok := s.cleanups[sessionID]
	return recipe, ok, nil
}
