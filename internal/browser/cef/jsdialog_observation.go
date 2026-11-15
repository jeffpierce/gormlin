//go:build windows || darwin || linux

package cef

import "sort"

// Dialog callbacks stay authoritative even when the ordinary event queue is
// full. This is a projection of native retained IDs, not permission to answer.
func (h *Host) ObserveJSDialogs() ([]Event, <-chan struct{}) {
	h.initLifecycle()
	h.life.mu.Lock()
	defer h.life.mu.Unlock()
	events := make([]Event, 0, len(h.life.dialogs))
	for _, event := range h.life.dialogs {
		events = append(events, event)
	}
	sort.Slice(events, func(i, j int) bool { return events[i].JSDialog.DialogID < events[j].JSDialog.DialogID })
	return events, h.life.dialogChanged
}
func (h *Host) rememberJSDialog(event Event) {
	h.initLifecycle()
	h.life.mu.Lock()
	defer h.life.mu.Unlock()
	h.life.dialogs[event.JSDialog.DialogID] = event
	close(h.life.dialogChanged)
	h.life.dialogChanged = make(chan struct{})
}
func (h *Host) forgetJSDialog(id uint64) {
	h.initLifecycle()
	h.life.mu.Lock()
	defer h.life.mu.Unlock()
	if _, ok := h.life.dialogs[id]; !ok {
		return
	}
	delete(h.life.dialogs, id)
	close(h.life.dialogChanged)
	h.life.dialogChanged = make(chan struct{})
}
