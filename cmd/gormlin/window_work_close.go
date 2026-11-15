package main

import (
	"context"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/message"
)

type windowWorkCloseState struct {
	attempt        *message.CloseAttempt
	nativeAttempt  *cef.ShutdownAttempt
	nativeDeclined bool
	resumePending  bool
	normal         *windowNormal
	startupCancel  context.CancelFunc
	startupDone    chan struct{}
}

func (w *windowStartup) fenceNormalWork(ctx context.Context, normal *windowNormal) error {
	w.closeWork.normal = normal
	if err := w.recovery.suspend(ctx, false); err != nil {
		return err
	}
	if normal == nil {
		return w.lanes.WaitOrdinary(ctx)
	}
	if normal.browser != nil {
		normal.browser.fenceOrdinaryWork()
	}
	if normal.facePermissions != nil {
		normal.facePermissions.SuspendForClose()
	}
	if normal.authority != nil && w.closeWork.attempt == nil {
		w.closeWork.attempt = normal.authority.BeginReversibleClose()
	}
	if w.closeWork.attempt != nil {
		if err := w.closeWork.attempt.Wait(ctx); err != nil {
			return err
		}
	}
	if normal.facePermissions != nil {
		if err := normal.facePermissions.WaitForClose(ctx); err != nil {
			return err
		}
	}
	if err := w.lanes.WaitOrdinary(ctx); err != nil {
		return err
	}
	if normal.browser != nil {
		return normal.browser.waitOrdinaryWork(ctx)
	}
	return nil
}
func (w *windowStartup) resumeNormalWork(ctx context.Context) error {
	if w.closeWork.attempt != nil {
		if err := w.closeWork.attempt.Wait(ctx); err != nil {
			return err
		}
	}
	if n := w.closeWork.normal; n != nil && n.facePermissions != nil {
		if err := n.facePermissions.WaitForClose(ctx); err != nil {
			return err
		}
	}
	if w.closeWork.attempt != nil {
		if err := w.closeWork.attempt.Resume(context.Background()); err != nil {
			return err
		}
	}
	if n := w.closeWork.normal; n != nil && n.facePermissions != nil {
		n.facePermissions.ResumeAfterDeclinedClose()
	}
	if n := w.closeWork.normal; n != nil && n.browser != nil {
		n.browser.resumeOrdinaryWork()
		// The native attempt has reopened, and this is a fresh work epoch.
		// Resume only future presentation/Home continuations, before exposing
		// ordinary routes; never run them against the canceled close epoch.
		n.browser.resumeDeclinedPresentation()
	}
	w.mu.Lock()
	w.closeWork = windowWorkCloseState{}
	w.closing = false
	w.mu.Unlock()
	w.lanes.ResumeAfterDeclinedClose()
	w.gate.ResumeAfterDeclinedClose()
	w.recovery.resume()
	return cef.ErrCloseDeclined
}
