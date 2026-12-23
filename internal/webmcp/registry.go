package webmcp

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bounds of the host registry and the call machinery.
const (
	maxTabs          = 64
	maxCallsHost     = 16
	maxConsentsHost  = 8
	maxQueue         = 256
	maxQueuePerTab   = 32
	maxSettledAnswer = 64

	// A call has no time limit: consent, execution, a page's interaction with
	// the person and a declarative navigation all wait until they settle or the
	// call is stopped. lateResultWait bounds only cleanup after the call has
	// already ended: how long its slot stays reserved to observe a late page
	// result before it is released.
	lateResultWait   = 60 * time.Second
	maxCallEvents    = 16
	maxInputBytes    = seam.WebMCPMaxExecuteInputBytes
	maxGrantOrigins  = 256
	maxGrantsOrigin  = 64
	maxPreviewBytes  = 2048
	maxConsentDescr  = 1024
	maxPageTitle     = 256
	maxInteractionsC = seam.WebMCPMaxInteractionsPerCall
)

// toolRec is one registered tool and its digest.
type toolRec struct {
	tool   seam.WebMCPPageTool
	digest string
}

// entry is the registry's view of one tab's live context. It exists from the
// context's hello until the context is released, the renderer is gone or the
// tab closes.
type entry struct {
	handle   int32
	private  bool
	context  seam.BrowserReadContext
	frameURL string
	origin   string
	state    seam.WebMCPRegistryState
	cause    string
	tools    []toolRec
	seq      int64
}

func (e *entry) find(name string) *toolRec {
	for i := range e.tools {
		if e.tools[i].tool.Name == name {
			return &e.tools[i]
		}
	}
	return nil
}

// unavailableCause says why an entry cannot take a call, "" when it can.
func (e *entry) unavailableCause() string {
	switch e.state {
	case seam.WebMCPRegistryReady:
		return ""
	case seam.WebMCPRegistryInsecure:
		return seam.WebMCPCauseInsecureContext
	case seam.WebMCPRegistryDegraded:
		return seam.WebMCPCauseDegraded
	}
	if e.cause != "" {
		return e.cause
	}
	return seam.WebMCPCauseNotInstalled
}

// entryFor is the registry entry of a tab, false when the tab has none. The
// caller holds s.mu.
func (s *Service) entryFor(handle int32) (*entry, bool) {
	e, ok := s.entries[handle]
	return e, ok
}

// noneView describes a tab with no live document to report: no entry, or an
// entry in state none. A cleared entry is still that of the document that was
// released, so origin and URL come from the tab owner's current URL; the cause
// is the entry's unless that URL's scheme can never carry the polyfill.
func (s *Service) noneView(tabURL string, e *entry) (origin, url, cause string) {
	origin, _ = originOf(tabURL)
	cause = s.absentCause(tabURL)
	if e != nil && cause != seam.WebMCPCauseSchemeUnsupported {
		cause = e.unavailableCause()
	}
	return origin, s.redactURL(tabURL), cause
}

// absentCause says why a tab with this URL has no entry at all.
func (s *Service) absentCause(tabURL string) string {
	if cause := schemeCause(tabURL); cause == seam.WebMCPCauseSchemeUnsupported {
		return cause
	}
	if len(s.entries) >= maxTabs {
		return seam.WebMCPCauseRegistryFull
	}
	return seam.WebMCPCauseNotInstalled
}
