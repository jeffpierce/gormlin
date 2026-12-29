//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
)

// agentFrameWait bounds how long Capture waits for a frame painted after the
// request; the windowless browser paints on its own timer.
const agentFrameWait = 2 * time.Second

// AgentSession is one headless agent browser: the windowless, in-memory-context
// browser of web_fetch, plus native input and screenshots. It has no view and
// no window, so nothing an agent does with it reaches the operator's screen,
// cursor, focus or profile.
type AgentSession struct{ *FetchSession }

// OpenAgentBrowser creates a headless agent browser that starts loading url.
// The native layer verifies its request context is neither profile's and is in
// memory; otherwise the browser is closed and the cause returned.
func (h *Host) OpenAgentBrowser(ctx context.Context, url string) (*AgentSession, error) {
	t := h.OpenAgentBrowserTicket(ctx, url)
	o, err := t.Wait(ctx)
	if err != nil {
		t.Abandon()
		return nil, err
	}
	return o.Session, nil
}

// Handle is the native handle, for logs and read correlation only.
func (s *AgentSession) Handle() Handle { return s.handle }

func (s *AgentSession) agentInput(ctx context.Context, unit string, call func(C.int) C.int) error {
	return s.host.sendUnobservedInput(ctx, s.handle, unit, s.windowlessCall, func() error {
		if call(C.int(s.handle)) == 0 {
			return s.gone(unit)
		}
		return nil
	})
}

func (s *AgentSession) gone(unit string) error {
	return &DispatchError{Code: "agent_browser_gone", Cause: fmt.Errorf("cef: agent browser %d is closed (%s)", s.handle, unit)}
}

func (s *AgentSession) Navigate(ctx context.Context, url string) error {
	return s.windowlessCall(ctx, func() error {
		u := utf16Units(url)
		accepted := C.shim_load_url(C.int(s.handle), u16ptr(u), C.int(len(u)))
		if accepted == 0 {
			return fmt.Errorf("cef: navigation refused: agent browser %d main frame unavailable", s.handle)
		}
		return nil
	})
}

func (s *AgentSession) Back(ctx context.Context) error {
	return s.history(ctx, "back", func(h C.int) C.int { return C.shim_go_back(h) })
}

func (s *AgentSession) Forward(ctx context.Context) error {
	return s.history(ctx, "forward", func(h C.int) C.int { return C.shim_go_forward(h) })
}

func (s *AgentSession) history(ctx context.Context, direction string, call func(C.int) C.int) error {
	return s.windowlessCall(ctx, func() error {
		if call(C.int(s.handle)) == 0 {
			return &DispatchError{Code: "no_history", Cause: fmt.Errorf("cef: no %s history", direction)}
		}
		return nil
	})
}

func (s *AgentSession) Reload(ctx context.Context) error {
	return s.windowlessCall(ctx, func() error { C.shim_reload(C.int(s.handle)); return nil })
}

func (s *AgentSession) MouseMove(ctx context.Context, x, y int32) error {
	return s.agentInput(ctx, "mouse_move", func(h C.int) C.int { return C.shim_agent_mouse_move(h, C.int(x), C.int(y)) })
}

// Click waits until the page can take it and returns once the page has it.
func (s *AgentSession) Click(ctx context.Context, x, y int32) error {
	spec := observedInputSpec{unit: "click", kind: observeClick, first: x, second: y}
	return s.host.observeInput(ctx, s.handle, spec, s.windowlessCall, func() error {
		if C.shim_agent_mouse_click(C.int(s.handle), C.int(x), C.int(y)) == 0 {
			return s.gone("click")
		}
		return nil
	})
}

// documentNamedTimeout bounds AwaitDocument. A page without a script context (a
// picture, a PDF) may never name itself.
const documentNamedTimeout = time.Second

// AwaitDocument returns whether the renderer has named the document this
// browser shows. CEF can report a page as loaded before that, and a read sent
// in between goes to the page being replaced and is never answered.
func (s *AgentSession) AwaitDocument(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, documentNamedTimeout)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		s.host.reads.mu.Lock()
		named := s.host.reads.shown[s.handle].doc.Valid()
		s.host.reads.mu.Unlock()
		if named {
			return true
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return false
		}
	}
}

// AwaitFrames is Host.AwaitFrames for this browser.
func (s *AgentSession) AwaitFrames(ctx context.Context) error {
	return s.host.observeInput(ctx, s.handle, observedInputSpec{unit: "frames", kind: awaitFrames}, s.windowlessCall, nil)
}

func (s *AgentSession) Wheel(ctx context.Context, x, y, dx, dy int32) error {
	return s.agentInput(ctx, "wheel", func(h C.int) C.int {
		return C.shim_agent_mouse_wheel(h, C.int(x), C.int(y), C.int(dx), C.int(dy))
	})
}

// Keys dispatches one coherent stroke (or surrogate pair) as one native unit.
func (s *AgentSession) Keys(ctx context.Context, events []KeyInput) error {
	sequence := append([]KeyInput(nil), events...)
	return s.host.sendUnobservedInput(ctx, s.handle, "key", s.windowlessCall, func() error {
		for i, e := range sequence {
			if C.shim_agent_key(C.int(s.handle), C.int(e.EventType), C.int(e.WindowsKeyCode), C.int(e.Modifiers), C.ushort(e.Character)) == 0 {
				return &DispatchError{Code: "agent_browser_gone", EffectStarted: i > 0, Cause: fmt.Errorf("cef: agent browser %d is closed (key)", s.handle)}
			}
		}
		return nil
	})
}

type agentFrame struct {
	width, height int
	seq           uint64
	bgra          []byte
}

// Capture returns the page as a PNG of the browser's own view, taken from a
// frame painted after this call began. No window, screen or compositor of the
// operator is involved.
func (s *AgentSession) Capture(ctx context.Context) (capture.Result, error) {
	started := time.Now().UTC()
	floor, err := s.frameSeq(ctx)
	if err != nil {
		return capture.Result{}, err
	}
	if err := s.windowlessCall(ctx, func() error {
		if C.shim_agent_invalidate(C.int(s.handle)) == 0 {
			return &DispatchError{Code: "agent_browser_gone", Cause: fmt.Errorf("cef: agent browser %d is closed (invalidate)", s.handle)}
		}
		return nil
	}); err != nil {
		return capture.Result{}, err
	}
	deadline := time.NewTimer(agentFrameWait)
	defer deadline.Stop()
	for {
		frame, ok, err := s.readFrame(ctx, floor)
		if err != nil {
			return capture.Result{}, err
		}
		if ok {
			return encodeAgentFrame(frame, s.handle, started)
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-deadline.C:
			return capture.Result{}, errors.New("cef: agent browser painted no new frame within the capture wait")
		case <-ctx.Done():
			return capture.Result{}, ctx.Err()
		}
	}
}

// frameSeq is the sequence of the stored frame, zero before the first paint.
func (s *AgentSession) frameSeq(ctx context.Context) (uint64, error) {
	var seq uint64
	err := s.windowlessCall(ctx, func() error {
		var w, h C.int
		var n C.ulonglong
		if C.shim_agent_frame_info(C.int(s.handle), &w, &h, &n) != 0 {
			seq = uint64(n)
		}
		return nil
	})
	return seq, err
}

// readFrame copies the stored frame when its sequence is above floor.
func (s *AgentSession) readFrame(ctx context.Context, floor uint64) (agentFrame, bool, error) {
	var f agentFrame
	var ok bool
	err := s.windowlessCall(ctx, func() error {
		var w, h C.int
		var n C.ulonglong
		if C.shim_agent_frame_info(C.int(s.handle), &w, &h, &n) == 0 || uint64(n) <= floor {
			return nil
		}
		buf := make([]byte, int(w)*int(h)*4)
		if C.shim_agent_frame_copy(C.int(s.handle), (*C.uchar)(&buf[0]), C.int(len(buf))) == 0 {
			return fmt.Errorf("cef: agent browser %d frame copy failed", s.handle)
		}
		f, ok = agentFrame{width: int(w), height: int(h), seq: uint64(n), bgra: buf}, true
		return nil
	})
	return f, ok, err
}

func encodeAgentFrame(f agentFrame, handle Handle, started time.Time) (capture.Result, error) {
	img := image.NewNRGBA(image.Rect(0, 0, f.width, f.height))
	for i := 0; i+3 < len(f.bgra); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = f.bgra[i+2], f.bgra[i+1], f.bgra[i], 255
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return capture.Result{}, fmt.Errorf("cef: agent browser %d frame PNG encode: %w", handle, err)
	}
	return capture.Result{PNG: out.Bytes(), Width: f.width, Height: f.height, Metadata: capture.Metadata{
		Source: "cef-offscreen-frame", BrowserID: int64(handle), StartedAt: started, CompletedAt: time.Now().UTC(),
		TimestampBasis: "host_request_interval; frame_painted_after_request",
		PixelFormat:    "PNG", ColorLimitation: "offscreen_paint_buffer; HDR_fidelity_unqualified",
		HostAnnotationsIncluded: false, OSCursorExcluded: true,
		Consistency: "frame_painted_after_request; DOM_and_pixels_not_atomic",
	}}, nil
}
