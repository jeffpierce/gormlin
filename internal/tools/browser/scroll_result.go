package browser

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

func scrollAxis(direction string) string {
	if direction == "left" || direction == "right" {
		return "horizontal"
	}
	return "vertical"
}

func observedScrollMessage(direction string, amount int32, before, after dom.ViewportRead) string {
	var changes []string
	changes = append(changes,
		offsetMovement("page", "horizontal", direction, before.ScrollX, after.ScrollX),
		offsetMovement("page", "vertical", direction, before.ScrollY, after.ScrollY))
	if before.TargetScroller != nil && after.TargetScroller != nil &&
		before.TargetScroller.Kind == "nested" && after.TargetScroller.Kind == "nested" {
		changes = append(changes,
			offsetMovement("nested scroller", "horizontal", direction, before.TargetScroller.ScrollX, after.TargetScroller.ScrollX),
			offsetMovement("nested scroller", "vertical", direction, before.TargetScroller.ScrollY, after.TargetScroller.ScrollY))
	}
	observed := make([]string, 0, len(changes)+1)
	for _, change := range changes {
		if change != "" {
			observed = append(observed, change)
		}
	}
	if before.ScrollX == after.ScrollX && before.ScrollY == after.ScrollY &&
		before.TargetScroller != nil && after.TargetScroller != nil &&
		before.TargetScroller.Kind == "nested" && after.TargetScroller.Kind == "nested" {
		observed = append(observed, "page did not move")
	}
	return fmt.Sprintf("Scrolled %s %dpx: %s (confirmed by readback)", direction, amount, strings.Join(observed, "; "))
}

func offsetMovement(owner, axis, direction string, before, after float64) string {
	if before == after {
		return ""
	}
	if axis == scrollAxis(direction) {
		return fmt.Sprintf("%s moved %g to %g", owner, before, after)
	}
	return fmt.Sprintf("%s %s offset moved %g to %g", owner, axis, before, after)
}

func noScrollEffectMessage(direction string, before dom.ViewportRead) string {
	axis := scrollAxis(direction)
	message := fmt.Sprintf("Scroll had no effect: page %s offset stayed at %g", axis, documentOffset(before, axis))
	if before.TargetScroller != nil && before.TargetScroller.Kind == "nested" {
		message += fmt.Sprintf("; nested scroller %s offset stayed at %g", axis, targetOffset(before, axis))
	}
	return message
}

func documentOffset(view dom.ViewportRead, axis string) float64 {
	if axis == "horizontal" {
		return view.ScrollX
	}
	return view.ScrollY
}

func targetOffset(view dom.ViewportRead, axis string) float64 {
	if axis == "horizontal" {
		return view.TargetScroller.ScrollX
	}
	return view.TargetScroller.ScrollY
}
