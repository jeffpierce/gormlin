//go:build windows

package cef

import "context"

func (h *Host) PresentationIdentity(ctx context.Context, handle Handle) (PresentationIdentity, error) {
	view, err := h.WindowHandleContext(ctx, handle)
	return PresentationIdentity{View: view}, err
}

func (h *Host) DispatchPresentation(ctx context.Context, _ Handle, _ PresentationIdentity, fn func() error) error {
	return h.DoContext(ctx, fn)
}
