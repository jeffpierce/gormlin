//go:build darwin

package cef

/*
#include "shim_presentation_mac.h"
*/
import "C"

import (
	"context"
	"errors"
)

func presentationIdentityOnHost(handle Handle) (PresentationIdentity, error) {
	r := C.shim_mac_content_get(C.int(handle))
	if r == nil || r.closing != 0 || r.page == nil {
		return PresentationIdentity{}, errors.New("cef: capture content lifetime unavailable")
	}
	return PresentationIdentity{View: uintptr(r.page), BrowserID: int(r.browser_id),
		Incarnation: uint64(r.incarnation), GeometryRevision: uint64(r.geometry_revision)}, nil
}

func (h *Host) PresentationIdentity(ctx context.Context, handle Handle) (PresentationIdentity, error) {
	type result struct {
		identity PresentationIdentity
		err      error
	}
	reply := make(chan result, 1)
	err := h.DoContext(ctx, func() error {
		identity, err := presentationIdentityOnHost(handle)
		reply <- result{identity, err}
		return nil
	})
	if err != nil {
		return PresentationIdentity{}, err
	}
	r := <-reply
	return r.identity, r.err
}

// Guard each AppKit capture callback before it can dereference a saved view.
func (h *Host) DispatchPresentation(ctx context.Context, handle Handle, expected PresentationIdentity, fn func() error) error {
	return h.DoContext(ctx, func() error {
		current, err := presentationIdentityOnHost(handle)
		if err != nil {
			return err
		}
		if current != expected {
			return errors.New("cef: capture target lifetime or geometry changed")
		}
		return fn()
	})
}
