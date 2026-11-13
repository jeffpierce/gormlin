package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// focusNativeTab transfers keyboard ownership only to a visible child while
// the operator owns input. The current ownership revision is checked again on
// the native thread immediately before the focus effect.
func (b *browserWiring) focusNativeTab(ctx context.Context, host *cef.Host, handle cef.Handle, tabID, reason string, visible bool) error {
	owner := b.ownerSnapshot()
	b.mu.Lock()
	targetID, generation := b.targetID, b.generation
	b.mu.Unlock()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true,
		"focus_attempt", false, "reason", reason, "handle", handle, "tab_id", tabID,
		"target_id", targetID, "generation", generation, "owner_state", owner.State,
		"owner_revision", owner.Revision, "visible", visible, "confirmed", false}
	if !visible || owner.State != "human" || b.ownership == nil {
		skip := "input_not_human"
		if !visible {
			skip = "stage_not_visible"
		} else if b.ownership == nil {
			skip = "ownership_unavailable"
		}
		args = append(args, "outcome", "skipped", "skip_reason", skip)
		b.log.Info("browser native focus skipped", args...)
		return nil
	}
	args[5] = true
	// A shell click reported before this moment must not take the keyboard
	// back from the page this gives it to (browser_keyboard_return.go).
	b.mu.Lock()
	b.pageKeyboardAt = time.Now()
	b.mu.Unlock()
	guarded := cef.WithInputGuard(ctx, b.ownership.HumanGuard(owner.Revision))
	focusCtx, cancel := context.WithTimeout(guarded, 10*time.Second)
	defer cancel()
	err := host.FocusContext(focusCtx, handle)
	if err != nil {
		args = append(args, "outcome", "rejected", "error", err.Error())
		b.log.Warn("browser native focus attempt", append(args, "effect", "address_bar_focus_not_moved_to_the_page_view")...)
		return err
	}
	args = append(args, "outcome", "requested")
	b.log.Info("browser native focus attempt", args...)
	return nil
}
