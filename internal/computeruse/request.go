package computeruse

import (
	"errors"
	"strings"
	"unicode/utf16"
)

// ValidateRequest enforces the tool wire at the authority, irrespective of a
// provider's schema validation. ExpectedBounds is supplied only by the host.
func ValidateRequest(req Request) error {
	if req.ReleaseAction != "" {
		return errors.New("host_cleanup_recipe_only")
	}
	_, known := inputMode(req)
	if !known && req.Action != "start" && req.Action != "stop" && req.Action != "status" {
		return errors.New("unknown_action")
	}
	if req.Button != "" && req.Button != "left" && req.Button != "middle" && req.Button != "right" {
		return errors.New("unknown_mouse_button")
	}
	for _, value := range []string{req.Action, req.WindowID, req.ElementID, req.ObservationID, req.Text, req.Key, req.Button} {
		if strings.ContainsRune(value, 0) {
			return errors.New("input_contains_nul")
		}
	}
	if len(req.WindowID) > 256 || len(req.ElementID) > 1024 || len(req.ObservationID) > 128 || len(req.Key) > 128 {
		return errors.New("identifier_or_key_too_long")
	}
	if len(req.Text) > 32768 || len(utf16.Encode([]rune(req.Text))) > 8192 {
		return errors.New("text_exceeds_8192_utf16_units")
	}
	if req.MaxNodes < 0 || req.MaxNodes > 600 {
		return errors.New("max_nodes_out_of_range")
	}
	if err := validateWindowGeometry(req); err != nil {
		return err
	}
	coordinates := []int{req.X, req.Y, req.ToX, req.ToY}
	if req.Action == "window_move" {
		// A window may legitimately sit at negative screen coordinates (a
		// monitor left of or above the primary).
		coordinates = []int{req.ToX, req.ToY}
	}
	for _, coordinate := range coordinates {
		if coordinate < 0 || coordinate > 2147483647 {
			return errors.New("coordinate_out_of_range")
		}
	}
	if req.DeltaX < -10 || req.DeltaX > 10 || req.DeltaY < -10 || req.DeltaY > 10 {
		return errors.New("scroll_delta_out_of_range")
	}
	return nil
}
