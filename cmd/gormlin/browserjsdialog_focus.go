package main

import (
	"context"
	"errors"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// A page modal needs shell keyboard focus. Every queued handoff is revoked
// when the exact dialog ends or a newer view/tab selection hides its surface.
func (b *browserWiring) focusShellForDialog(id uint64, handle cef.Handle, active bool) {
	if b.focusAddress == nil || b.adapter == nil {
		return
	}
	host := b.adapter.host
	waiting := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, d := range b.pageAccess.dialogs {
			if d.dialogID == id {
				return nil
			}
		}
		return cef.ErrJSDialogGone
	}
	focus := func() error {
		if err := waiting(); err != nil {
			return err
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if !b.stageVisible {
			return errors.New("browser dialog surface is not visible")
		}
		for _, d := range b.pageAccess.dialogs {
			if d.dialogID == id && !d.dialog.Popup && d.dialog.TabID != "" && b.activeHandle != handle {
				return errors.New("browser dialog tab is no longer selected")
			}
		}
		return nil
	}
	inputCtx := host.JSDialogFocusContext(cef.WithAdditionalInputGuard(context.Background(), waiting), id)
	applied, err := host.SetPageInputContext(inputCtx, handle, false)
	b.log.Debug("browser js dialog page input", "module", "browser", "dialog_id", id, "page_input", "off", "applied", applied, "error", err)
	if !active {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(250 * time.Millisecond)
		}
		if waiting() != nil {
			return
		}
		if focus() != nil {
			continue
		}
		guarded := host.JSDialogFocusContext(cef.WithAdditionalInputGuard(context.Background(), focus), id)
		ctx, cancel := context.WithTimeout(guarded, 2*time.Second)
		before, after, blurErr := host.PageFocusOwnerContext(ctx, handle, true)
		err := b.focusAddress(ctx)
		cancel()
		b.log.Info("browser js dialog focus owner", "module", "browser", "receipt", true, "dialog_id", id,
			"attempt", attempt+1, "focus_owner_before", before, "focus_owner_after", after, "shell_focus_error", err, "error", blurErr)
		if err != nil {
			return
		}
	}
}
