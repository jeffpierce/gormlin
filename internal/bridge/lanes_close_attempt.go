package bridge

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (l *Lanes) BeginReversibleClose() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.closing {
		return
	}
	l.closing = true
	l.jobCancel()
}
func (l *Lanes) ResumeAfterDeclinedClose() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || !l.closing {
		return
	}
	l.closing = false
	l.jobCtx, l.jobCancel = context.WithCancel(l.lifetime)
}
func CloseSafeBrowserAction(action seam.BrowserControlAction) bool {
	switch action {
	case "state", "js_dialog_accept", "js_dialog_dismiss", "retry_session_save", "retry_secure_cookie_save", "retry_close", BrowserActionStop, "take_wheel", "stop_agent":
		return true
	case "page_permission_dismiss":
		return true
	}
	return false
}
