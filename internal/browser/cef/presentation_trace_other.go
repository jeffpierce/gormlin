//go:build darwin || linux

package cef

func (h *Host) noteBrowserPane(Handle, Rect, Rect, bool) {}
func (h *Host) noteBrowserPaneHidden(Handle)             {}
