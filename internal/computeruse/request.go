package computeruse

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

// MaxScrollDelta is the largest |delta_x| or |delta_y| per scroll action, in
// mouse-wheel notches (Windows sends WHEEL_DELTA*n per axis).
const MaxScrollDelta = 10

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
	for _, axis := range []struct {
		name  string
		delta int
	}{{"delta_x", req.DeltaX}, {"delta_y", req.DeltaY}} {
		if axis.delta < -MaxScrollDelta || axis.delta > MaxScrollDelta {
			return fmt.Errorf("scroll %s %d is out of range; use -%d..%d (wheel notches)", axis.name, axis.delta, MaxScrollDelta, MaxScrollDelta)
		}
	}
	return nil
}
