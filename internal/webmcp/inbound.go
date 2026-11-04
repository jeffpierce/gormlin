package webmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// run drains the inbound queue and the per-tab snapshot slots until ctx ends.
func (s *Service) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			s.drain()
		}
	}
}

// drain processes everything admitted so far: queued messages first, in
// arrival order, then the latest snapshot of each tab, so a hello is always
// applied before the tools that follow it.
func (s *Service) drain() {
	for {
		s.mu.Lock()
		queue, slots := s.queue, s.slots
		s.queue, s.slots = nil, map[int32]seam.WebMCPPageMessage{}
		s.perTab = map[int32]int{}
		s.mu.Unlock()
		if len(queue) == 0 && len(slots) == 0 {
			return
		}
		for _, msg := range queue {
			s.process(msg)
		}
		for _, msg := range slots {
			s.process(msg)
		}
	}
}

// decodeBody decodes a page body strictly: unknown fields and trailing data
// are page misbehavior, not something to tolerate.
func decodeBody(body string, into any) error {
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		// encoding/json quotes the page's own field names in some messages, so
		// only a fixed cause leaves this function.
		if strings.HasPrefix(err.Error(), "json: unknown field") {
			return errors.New("body_unknown_field")
		}
		return errors.New("body_malformed")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("body_trailing_data")
	}
	return nil
}

// process decodes and applies one message. A body that fails decoding or
// validation is dropped with its cause; it never changes state.
func (s *Service) process(msg seam.WebMCPPageMessage) {
	defer s.changed()
	var err error
	switch msg.Type {
	case internalReleased:
		s.mu.Lock()
		s.releaseLocked(msg.Handle, msg.Context)
		s.mu.Unlock()
	case seam.WebMCPMsgHello:
		err = s.onHello(msg)
	case seam.WebMCPMsgTools:
		err = s.onTools(msg)
	case seam.WebMCPMsgRejected:
		err = s.onRejected(msg)
	case seam.WebMCPMsgResult:
		err = s.onResult(msg)
	case seam.WebMCPMsgNavigating:
		err = s.onNavigating(msg)
	case seam.WebMCPMsgInteraction:
		err = s.onInteraction(msg)
	}
	if errors.Is(err, errLateResult) {
		s.log.Info("webmcp.inbound.dropped", "receipt", true, "handle", msg.Handle, "context_id", msg.Context.ContextID, "type", msg.Type, "bytes", len(msg.Body), "cause", err.Error())
	} else if err != nil {
		s.log.Warn("webmcp.inbound.dropped", "handle", msg.Handle, "context_id", msg.Context.ContextID, "type", msg.Type, "bytes", len(msg.Body), "cause", err.Error())
	}
}
