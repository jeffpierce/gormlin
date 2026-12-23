//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"runtime/cgo"
	"strconv"
	"time"
)

// CaptureDocument is what one browser shows, read from the browser process:
// Chromium's committed URL and frame for the main document, and every local
// file any of its frames shows or has just stopped showing. The native
// navigation revision in ID tells a document from a later one at the same URL.
type CaptureDocument struct {
	URL string
	ID  string
	// Files are the file: URLs the live frames show, the main one included.
	Files []string
	// FileRun is the run whose gate opened every one of them; "" when any was
	// loaded with no gate holding, so its bytes were never checked.
	FileRun string
	// Replaced are file: URLs a frame stopped showing recently. A picture can
	// still hold their pixels: Chromium keeps the old page on screen until the
	// new one draws.
	Replaced   []ReplacedFile
	ObservedAt time.Time
}

// ReplacedFile is a local file a frame showed until At; Run is its FileRun.
type ReplacedFile struct {
	URL string
	Run string
	At  time.Time
}

// ReadCaptureDocument reads one browser's document in a single UI-thread step,
// so its parts belong to the same moment. It is empty while a frame of the
// browser cannot be named, as in the middle of a navigation.
func (h *Host) ReadCaptureDocument(ctx context.Context, handle Handle) (CaptureDocument, error) {
	return h.readCaptureDocument(handle, func(effect func() error) error { return h.DoContext(ctx, effect) })
}

func (s *AgentSession) ReadCaptureDocument(ctx context.Context) (CaptureDocument, error) {
	return s.host.readCaptureDocument(s.handle, func(effect func() error) error { return s.windowlessCall(ctx, effect) })
}

func (h *Host) readCaptureDocument(handle Handle, onUI func(func() error) error) (CaptureDocument, error) {
	if _, gone := h.RendererGone(handle); gone {
		return CaptureDocument{}, &ReadError{Code: RendererGoneCode, Cause: "CEF renderer has exited"}
	}
	// The effect sends its answer: a dispatch whose caller stopped waiting can
	// still run later, and must not write into a returned value.
	type answer struct {
		doc CaptureDocument
		err error
	}
	read := make(chan answer, 1)
	if err := onUI(func() error {
		doc, err := captureDocumentOnUI(handle)
		read <- answer{doc, err}
		return nil
	}); err != nil {
		return CaptureDocument{}, err
	}
	got := <-read
	return got.doc, got.err
}

type frameCollector struct {
	url, id string
	files   []string
}

//export goCefCaptureFrame
func goCefCaptureFrame(collector C.uintptr_t, isMain C.int, id *C.ushort, idLen C.int, raw *C.ushort, rawLen C.int) {
	c := cgo.Handle(collector).Value().(*frameCollector)
	url := decodeUTF16(raw, rawLen)
	if isMain != 0 {
		c.url, c.id = url, decodeUTF16(id, idLen)
	}
	if isFileURL(url) {
		c.files = append(c.files, url)
	}
}

// captureDocumentOnUI runs on the CEF UI thread only.
func captureDocumentOnUI(handle Handle) (CaptureDocument, error) {
	var c frameCollector
	token := cgo.NewHandle(&c)
	defer token.Delete()
	revision := uint64(C.shim_capture_document(C.int(handle), C.uintptr_t(token)))
	switch {
	case revision == 0:
		return CaptureDocument{}, errors.New("cef: the browser is gone or cannot be read")
	case revision == 1 || c.id == "":
		return CaptureDocument{}, nil
	case c.url == "": // the empty page a tab has before anything was opened in it
		c.url = "about:blank"
	}
	now := time.Now()
	run, replaced := fileScopes.observe(handle, c.files, now)
	return CaptureDocument{URL: c.url, Files: c.files, FileRun: run, Replaced: replaced, ObservedAt: now,
		ID: strconv.Itoa(int(handle)) + "/" + c.id + "/" + strconv.FormatUint(revision, 10)}, nil
}
