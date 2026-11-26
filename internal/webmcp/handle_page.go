package webmcp

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	errRegistryFull = errors.New("registry_full")
	errNotLive      = errors.New("context_not_live")
	errNotReady     = errors.New("registry_not_ready")
	errSeqStale     = errors.New("seq_stale")
)

// onHello starts the entry of a new context, replacing whatever the tab had.
func (s *Service) onHello(msg seam.WebMCPPageMessage) error {
	var body seam.WebMCPPageHello
	if err := decodeBody(msg.Body, &body); err != nil {
		return err
	}
	origin, cause := originOf(msg.FrameURL)
	e := &entry{handle: msg.Handle, context: msg.Context, frameURL: msg.FrameURL, origin: origin, state: seam.WebMCPRegistryReady}
	switch {
	case !body.Secure:
		e.state, e.cause = seam.WebMCPRegistryInsecure, seam.WebMCPCauseInsecureContext
	case origin == "":
		e.state, e.cause = seam.WebMCPRegistryNone, cause
	}

	// Lookup is outside the service lock (the tab owner has its own lock).
	// A close between lookup and publication invalidates it and forces a reread.
	for {
		s.mu.Lock()
		revision := s.closeRevision
		s.mu.Unlock()
		tab, live := s.cfg.Tabs.Lookup(msg.Handle)
		s.mu.Lock()
		if revision != s.closeRevision {
			s.mu.Unlock()
			continue
		}
		if !live {
			s.mu.Unlock()
			return errNotLive
		}
		e.private = tab.Private
		break
	}
	defer s.mu.Unlock()
	old := s.entries[msg.Handle]
	if old == nil && len(s.entries) >= maxTabs {
		s.log.Warn("webmcp.registry.rejected", "effect", "page_tools_not_registered", "handle", msg.Handle, "context_id", msg.Context.ContextID, "cause", seam.WebMCPCauseRegistryFull)
		return errRegistryFull
	}
	s.entries[msg.Handle] = e
	s.log.Info("webmcp.registry.updated", "receipt", true, "handle", msg.Handle, "context_id", msg.Context.ContextID,
		"origin", privateLogField(e.private, e.origin), "transition", "hello->"+string(e.state), "cause", e.cause, "replaced", old != nil)
	s.helloCallLocked(e)
	return nil
}

// helloCallLocked settles what a new context means for the tab's call: a call
// waiting for its next document gets it, a call bound to the old context can
// never settle.
func (s *Service) helloCallLocked(e *entry) {
	c := s.byTab[e.handle]
	if c == nil || c.context == e.context {
		return
	}
	if c.phase != phaseNavigating {
		s.terminateLocked(c, nil, fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseContextReleased, ""))
		return
	}
	c.context, c.phase = e.context, phaseDocument
	s.deliverLocked(c, callEvent{kind: evNextDocument, nextContext: e.context, nextURL: e.frameURL, nextState: e.state, nextCause: e.cause})
}

// onTools replaces the entry's tool list with the page's latest snapshot.
func (s *Service) onTools(msg seam.WebMCPPageMessage) error {
	var body seam.WebMCPPageTools
	if err := decodeBody(msg.Body, &body); err != nil {
		return err
	}
	recs, err := validateSnapshot(body)
	if err != nil {
		return err
	}
	s.mu.Lock()
	e := s.entries[msg.Handle]
	if e == nil || e.context != msg.Context {
		s.mu.Unlock()
		return errNotLive
	}
	if e.state != seam.WebMCPRegistryReady {
		s.mu.Unlock()
		return errNotReady
	}
	if body.Seq <= e.seq {
		s.mu.Unlock()
		return errSeqStale
	}
	added, removed, changed := diffTools(e.tools, recs)
	e.tools, e.seq = recs, body.Seq
	origin, frame, private := e.origin, e.frameURL, e.private
	s.mu.Unlock()
	s.log.Info("webmcp.registry.updated", "receipt", true, "handle", msg.Handle, "context_id", msg.Context.ContextID, "origin", privateLogField(private, origin),
		"seq", body.Seq, "tool_count", len(recs), "added", added, "removed", removed, "changed", changed, "bytes", len(msg.Body))
	if !private {
		s.index.note(origin, pagePath(frame), recs)
	}
	return nil
}

func privateLogField(private bool, value string) string {
	if private {
		return ""
	}
	return value
}

// diffTools counts tools added, removed and changed (same name, new digest).
func diffTools(before, after []toolRec) (added, removed, changed int) {
	old := make(map[string]string, len(before))
	for _, rec := range before {
		old[rec.tool.Name] = rec.digest
	}
	for _, rec := range after {
		digest, existed := old[rec.tool.Name]
		switch {
		case !existed:
			added++
		case digest != rec.digest:
			changed++
		}
		delete(old, rec.tool.Name)
	}
	return added, len(old), changed
}

// onRejected records a tool the polyfill refused to register.
func (s *Service) onRejected(msg seam.WebMCPPageMessage) error {
	var body seam.WebMCPPageRejected
	if err := decodeBody(msg.Body, &body); err != nil {
		return err
	}
	if err := validateRejected(body); err != nil {
		return err
	}
	s.mu.Lock()
	e := s.entries[msg.Handle]
	live := e != nil && e.context == msg.Context
	s.mu.Unlock()
	if !live {
		return errNotLive
	}
	s.log.Warn("webmcp.registry.rejected", "effect", "page_tools_not_registered", "handle", msg.Handle, "context_id", msg.Context.ContextID,
		"kind", string(body.Kind), "cause", body.Cause, "name_len", units(body.Name))
	return nil
}
