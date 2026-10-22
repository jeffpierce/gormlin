package bridge

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const shellFocusObservationEvent = "shell.focus.observe"

type ShellFocusDOMObservation struct {
	ObservationID string
	Point         string
	PointerType   string
	DocumentFocus bool
	ActiveElement string
	EventTrusted  bool
	Settled       bool
}

type ShellFocusNativeObservation struct {
	Readback         string
	Foreground       string
	FocusedWindow    string
	ContentFocused   string
	ShellViewFocused string
}

type ShellFocusObservationHandler func(context.Context, ShellFocusDOMObservation) (ShellFocusNativeObservation, error)

func readShellFocusDOMObservation(event seam.UIEvent) (ShellFocusDOMObservation, error) {
	if event.Event != shellFocusObservationEvent || event.Surface != "shell" || event.Level != "debug" {
		return ShellFocusDOMObservation{}, fmt.Errorf("event identity")
	}
	f := event.Fields
	if len(f) != 7 {
		return ShellFocusDOMObservation{}, fmt.Errorf("fields")
	}
	observation := ShellFocusDOMObservation{}
	var ok bool
	if observation.ObservationID, ok = f["observation_id"].(string); !ok || observation.ObservationID == "" || len(observation.ObservationID) > 64 {
		return ShellFocusDOMObservation{}, fmt.Errorf("observation_id")
	}
	if observation.Point, ok = f["point"].(string); !ok || !oneOf(observation.Point, "focus-settled", "pointerdown-settled", "pointerup-settled") {
		return ShellFocusDOMObservation{}, fmt.Errorf("point")
	}
	if observation.PointerType, ok = f["pointer_type"].(string); !ok || !oneOf(observation.PointerType, "none", "mouse", "pen", "touch", "unknown") {
		return ShellFocusDOMObservation{}, fmt.Errorf("pointer_type")
	}
	if observation.ActiveElement, ok = f["active_element_category"].(string); !ok || !oneOf(observation.ActiveElement, "composer", "other") {
		return ShellFocusDOMObservation{}, fmt.Errorf("active_element_category")
	}
	if observation.DocumentFocus, ok = f["document_has_focus"].(bool); !ok {
		return ShellFocusDOMObservation{}, fmt.Errorf("document_has_focus")
	}
	if observation.EventTrusted, ok = f["event_trusted"].(bool); !ok || !observation.EventTrusted {
		return ShellFocusDOMObservation{}, fmt.Errorf("event_trusted")
	}
	if observation.Settled, ok = f["settled"].(bool); !ok || !observation.Settled {
		return ShellFocusDOMObservation{}, fmt.Errorf("settled")
	}
	return observation, nil
}

func oneOf(value string, options ...string) bool {
	for _, option := range options {
		if value == option {
			return true
		}
	}
	return false
}
