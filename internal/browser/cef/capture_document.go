//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
)

// CaptureDocument is Chromium's committed main-frame URL and document
// identity. The native navigation revision disambiguates restoration of the
// same loader (for example, away and back during a capture).
type CaptureDocument struct {
	URL string
	ID  string
}

func (h *Host) ReadCaptureDocument(ctx context.Context, handle Handle) (CaptureDocument, error) {
	before, err := h.captureDocumentRevision(ctx, handle)
	if err != nil {
		return CaptureDocument{}, err
	}
	raw, _, err := h.observedRendererRead(ctx, handle, "frame_tree")
	if err != nil {
		return CaptureDocument{}, err
	}
	after, err := h.captureDocumentRevision(ctx, handle)
	if err != nil {
		return CaptureDocument{}, err
	}
	if before != after {
		return CaptureDocument{}, errors.New("cef: main frame changed while identifying the capture document")
	}
	var reply struct {
		FrameTree struct {
			Frame struct {
				ID, LoaderID, URL string
			}
		}
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return CaptureDocument{}, errors.New("cef: malformed capture frame tree")
	}
	frame := reply.FrameTree.Frame
	if frame.ID == "" || frame.LoaderID == "" || frame.URL == "" {
		return CaptureDocument{}, errors.New("cef: no committed main-frame document for capture")
	}
	return CaptureDocument{URL: frame.URL, ID: strconv.Itoa(int(handle)) + "/" +
		frame.ID + "/" + frame.LoaderID + "/" + strconv.FormatUint(after, 10)}, nil
}

func (h *Host) captureDocumentRevision(ctx context.Context, handle Handle) (uint64, error) {
	var revision uint64
	err := h.DoContext(ctx, func() error {
		revision = uint64(C.shim_document_revision(C.int(handle)))
		if revision == 0 {
			return errors.New("cef: no main-frame navigation revision for capture")
		}
		return nil
	})
	return revision, err
}

func (s *AgentSession) ReadCaptureDocument(ctx context.Context) (CaptureDocument, error) {
	return s.host.ReadCaptureDocument(ctx, s.handle)
}
