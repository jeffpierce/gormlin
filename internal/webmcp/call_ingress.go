package webmcp

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboundRecord retains its exact call owner through queued, detached and
// coalesced-slot work. Tokens exist only while a bounded record is retained;
// neither completed sequence numbers nor page bodies form another call ledger.
type inboundRecord struct {
	message  seam.WebMCPPageMessage
	owner    *call
	sequence uint64
}

type pendingTerminal struct {
	through        uint64
	target         seam.BrowserReadContext
	scoped         bool
	contextRelease bool // the original document may be left by a declarative submit
	err            *seam.WebMCPError
}

// All helpers ending in Locked run under Service.mu. None parses page data or
// waits on the inbound worker, so they are safe from native callbacks.
func (s *Service) inboundLocked(msg seam.WebMCPPageMessage) inboundRecord {
	r := inboundRecord{message: msg}
	if c := s.byTab[msg.Handle]; c != nil && !c.ingressSealed {
		c.ingressNext++
		if c.ingressPending == nil {
			c.ingressPending = map[uint64]struct{}{}
		}
		c.ingressPending[c.ingressNext] = struct{}{}
		r.owner, r.sequence = c, c.ingressNext
	}
	return r
}

func ingressReady(c *call, through uint64) bool {
	for sequence := range c.ingressPending {
		if sequence <= through {
			return false
		}
	}
	return true
}

func (s *Service) completeIngressLocked(r inboundRecord) {
	c := r.owner
	if c == nil {
		return
	}
	delete(c.ingressPending, r.sequence)
	s.flushTerminalLocked(c)
	if c.ingressChanged != nil {
		close(c.ingressChanged)
	}
	c.ingressChanged = make(chan struct{})
}

func (s *Service) processIngress(r inboundRecord) {
	defer func() { s.mu.Lock(); s.completeIngressLocked(r); s.mu.Unlock() }()
	s.process(r.message)
}

// A global lifecycle end supersedes a target-scoped failure still waiting for
// its prefix. Repeated global notifications do not grow an unbounded queue.
func (s *Service) terminateLocked(c *call, target *seam.BrowserReadContext, err *seam.WebMCPError) {
	s.recordTerminalLocked(c, target, err, false)
}

func (s *Service) terminateReleasedLocked(c *call, target seam.BrowserReadContext, err *seam.WebMCPError) {
	s.recordTerminalLocked(c, &target, err, true)
}

func (s *Service) recordTerminalLocked(c *call, target *seam.BrowserReadContext, err *seam.WebMCPError, release bool) {
	if s.calls[c.id] != c {
		return
	}
	// An obsolete scoped intent cannot hide a release of the current document.
	if c.terminal != nil && c.terminal.scoped && c.terminal.target != c.context {
		c.terminal = nil
	}
	// Release is weaker than a genuine global end or a valid Undeliverable.
	// Repeated release notifications also keep their original finite prefix.
	if c.terminal == nil || (c.terminal.scoped && !release) {
		terminal := &pendingTerminal{through: c.ingressNext, err: err, contextRelease: release}
		if target != nil {
			terminal.target, terminal.scoped = *target, true
		}
		c.terminal = terminal
	}
	s.flushTerminalLocked(c)
}

func (s *Service) flushTerminalLocked(c *call) {
	t := c.terminal
	if t == nil || !ingressReady(c, t.through) {
		return
	}
	c.terminal = nil
	if s.calls[c.id] != c || (t.scoped && c.context != t.target) || (t.contextRelease && c.phase == phaseNavigating) {
		return
	}
	// Target and navigation survival are decided after the admitted prefix,
	// atomically with nonblocking publication. A queue-full release must not
	// decide against phaseExecuting before an admitted navigating notice runs.
	c.terminate(t.err)
}

// Only the retained non-native owner waits. A seal atomically prevents later
// call-bound admission while joining every record already admitted, including
// a drain batch no longer visible in Service.queue. Timeout is not evidence.
func (s *Service) joinIngress(c *call, seal bool) {
	started := time.Now()
	s.mu.Lock()
	if seal {
		c.ingressSealed = true
	}
	through := c.ingressNext
	pending := len(c.ingressPending)
	s.mu.Unlock()
	s.log.Info("webmcp.call.ingress_join", "receipt", true, "call_id", c.id,
		"through", through, "pending_records", pending, "sealed", seal, "effect", "reservation_retained")
	s.mu.Lock()
	for !ingressReady(c, through) {
		if c.ingressChanged == nil {
			c.ingressChanged = make(chan struct{})
		}
		changed := c.ingressChanged
		s.mu.Unlock()
		<-changed
		s.mu.Lock()
	}
	s.mu.Unlock()
	s.log.Info("webmcp.call.ingress_joined", "receipt", true, "call_id", c.id,
		"through", through, "sealed", seal, "wait_ms", time.Since(started).Milliseconds())
}

func (s *Service) sealIngressIfReady(c *call) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.ingressSealed = true
	return ingressReady(c, c.ingressNext)
}
