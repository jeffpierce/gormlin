package computeruse

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func inputMode(req Request) (mode string, allowed bool) {
	switch req.Action {
	case "windows", "inspect", "screenshot", "window_rect":
		return "automation", true
	case "window_minimize", "window_maximize", "window_restore", "window_move", "window_resize":
		return "automation", true
	case "invoke", "set_value", "toggle", "select", "expand", "collapse", "scroll_into_view", "focus", "activate":
		return "automation", true
	case "scroll":
		if req.ElementID != "" {
			return "automation", true
		}
		return "pointer", true
	case "move", "click", "double_click", "right_click", "drag", "type_text", "key":
		return "pointer", true
	}
	return "", false
}

func (s *Service) action(ctx context.Context, req Request) (Response, error) {
	mode, allowed := inputMode(req)
	if !allowed {
		return refused("unknown_action"), nil
	}
	read := req.Action == "windows" || req.Action == "inspect" || req.Action == "screenshot" || req.Action == "window_rect"
	secure, ownTarget := false, ""
	if !read {
		if response, refuse := s.promptRefusal(req); refuse {
			return response, nil
		}
		secure = s.secureOpen()
	}
	s.mu.Lock()
	if s.state.Status != "active" {
		s.mu.Unlock()
		return refused("session_stopped"), nil
	}
	if read {
		mode = s.state.Mode
	}
	if !read {
		obs, ok := s.observations[req.ObservationID]
		if !ok || obs.Window == nil || obs.Window.ID != req.WindowID {
			s.mu.Unlock()
			return refused("fresh_window_observation_required"), nil
		}
		if ownProcessWindow(obs.Window) {
			if secure {
				s.mu.Unlock()
				return s.ownWindowRefusal(req.Action, obs.Window.ID), nil
			}
			ownTarget = obs.Window.ID
		}
		if req.ElementID != "" {
			// The model names an element by its outline reference; the platform is given its own identifier.
			id, found := observedElementID(obs.Elements, req.ElementID)
			if !found {
				s.mu.Unlock()
				return refused("element_not_in_observation"), nil
			}
			req.ElementID = id
		}
		bounds := obs.Window.Bounds
		req.ExpectedBounds = &bounds
		s.state.Target = obs.Window.Title
	}
	if req.WindowID != "" {
		s.state.WindowID = req.WindowID
		if window, ok := s.windows[req.WindowID]; ok {
			s.state.Target = window.Title
		} else {
			s.state.Target = req.WindowID
		}
	}
	s.state.Mode = mode
	s.state.Action = req.Action
	s.state.ElementID = req.ElementID
	s.state.ActionCount++
	s.state.UpdatedAt = time.Now().UTC()
	s.stateChanged()
	state := s.state
	sessionCtx := s.ctx
	indicatorShown := s.indicatorShown
	s.mu.Unlock()
	// The visible transition is acknowledged before the helper can receive
	// input. An indicator that was shown and can no longer be updated has lost
	// its Stop surface, so the session ends. A session that started without an
	// indicator (service.go Start) has none to update: on 2026-11-10 every
	// action of such a session was refused here as indicator_unavailable.
	if indicatorShown {
		if err := s.indicator.Update(state); err != nil {
			go s.stopFromIndicator("indicator_unavailable")
			return refused("indicator_unavailable"), nil
		}
	}
	if err := s.record("action_admitted", state, Response{}, 0); err != nil {
		go s.stopFromIndicator("receipt_unavailable")
		return refused("receipt_unavailable"), err
	}
	callCtx, cancel := context.WithTimeout(sessionCtx, requestDeadline(req))
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	if err := callCtx.Err(); err != nil {
		return refused("session_stopped"), nil
	}
	started := time.Now()
	if mayHoldInput(req.Action) {
		req.RecoveryID = fmt.Sprintf("%s/%d", state.SessionID, state.ActionCount)
		if err := s.prepareCleanup(state, req); err != nil {
			go s.stopFromIndicator("input_intent_unavailable")
			return refused("input_intent_unavailable"), err
		}
	}
	// A Secure tab can open while we prepare input. Record the refusal
	// through the normal completion path so it clears the cleanup intent.
	var response Response
	var err error
	if ownTarget != "" && s.secureOpen() {
		response = s.ownWindowRefusal(req.Action, ownTarget)
	} else {
		response, err = s.backend.Execute(callCtx, req)
	}
	if err != nil {
		response.OK = false
		if response.Message == "" {
			response.Message = err.Error()
		}
		if response.Cause == "" {
			response.Cause = "native_worker_failed"
		}
		if errors.Is(err, context.Canceled) {
			response.Cause = "cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			response.Cause = "native_worker_timeout"
		}
	}
	if read && response.OK {
		s.hideOwnWindows(req, &response)
	} else {
		// An input or failed response can carry the foreground window
		// (native_windows.go attaches it to an input failure).
		s.scrubOwnWindows(&response)
	}
	s.mu.Lock()
	if response.CleanupUnconfirmed {
		s.workerUncertain = true
	}
	if req.Action == "windows" && response.OK {
		s.windows = map[string]Window{}
		for _, w := range response.Windows {
			s.windows[w.ID] = w
		}
	}
	// Focus/geometry failures can change the desktop without holding any input.
	// Keep those recoverable. Partial key/button input or a lost input worker
	// instead requires cleanup before another action can be admitted.
	inputUncertain := !response.OK && response.EffectPossible && (strings.HasPrefix(response.Cause, "partial_key_") || strings.HasPrefix(response.Cause, "partial_text_") || strings.HasPrefix(response.Cause, "partial_mouse_") || strings.HasPrefix(response.Cause, "partial_drag_") || (err != nil && mayHoldInput(req.Action)))
	if inputUncertain {
		s.inputUncertain = true
	} else {
		s.pendingInput = nil
	}
	if !read && !response.OK && response.EffectPossible {
		s.observations = map[string]Response{}
		response.Message += " Observe the target again before deciding whether any further action is needed."
	}
	if s.state.Status == "active" && response.OK && response.Window != nil && read {
		response.ObservationID = string(seam.NewOpaqueID())
		if len(s.observations) >= 8 {
			s.observations = map[string]Response{}
		}
		// Never keep screenshot bytes in the current-state authority.
		saved := response
		saved.Screenshot = nil
		s.observations[response.ObservationID] = saved
		s.state.Target = response.Window.Title
		s.state.WindowID = response.Window.ID
		s.windows[response.Window.ID] = *response.Window
	}
	if isWindowManagement(req.Action) {
		s.afterWindowManagement(req, &response)
	}
	s.state.UpdatedAt = time.Now().UTC()
	s.stateChanged()
	state = s.state
	s.mu.Unlock()
	clearCleanup := mayHoldInput(req.Action) && !inputUncertain && !response.CleanupUnconfirmed
	if receiptErr := s.recordWithCleanup("action_observed", state, response, time.Since(started), clearCleanup); receiptErr != nil {
		go s.stopFromIndicator("receipt_unavailable")
		return response, receiptErr
	}
	if inputUncertain || response.CleanupUnconfirmed {
		s.requestStop(response.Cause)
	}
	return response, nil
}

func mayHoldInput(action string) bool {
	switch action {
	case "key", "type_text", "click", "double_click", "right_click", "drag":
		return true
	}
	return false
}
