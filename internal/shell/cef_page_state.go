//go:build windows || darwin || linux

package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxDeferredCEFStateBytes = 8 << 20

func isCEFShellURL(observedURL string) bool {
	parsed, err := url.Parse(observedURL)
	return err == nil && parsed.Scheme == "gormlin" && strings.EqualFold(parsed.Host, "shell")
}

// cefPageState is the single policy for replaceable shell state while a CEF
// renderer is activating. Window ownership and browser handles stay at the
// platform edge; the admission and replay rules do not.
type cefPageState struct {
	mu      sync.Mutex
	pending map[string]string
	active  bool
	retired bool
}

type cefPagePoster interface {
	PostShellMessage(cef.Handle, string) error
	WindowClosing() <-chan struct{}
	WindowClosed() <-chan struct{}
}

var cefLatestStateSchemas = [...]string{
	seam.SchemaStartupStatus,
	bridge.SchemaHostReady,
	bridge.SchemaBrowserState,
	bridge.SchemaConfigFileStatus,
}

func deferredCEFStateIdentity(kind, message string) (string, string) {
	if kind != "event" || len(message) > maxDeferredCEFStateBytes {
		return "", ""
	}
	var envelope struct {
		CorrelationID string `json:"correlation_id"`
		Payload       struct {
			Schema string `json:"schema_version"`
		} `json:"payload"`
	}
	if json.Unmarshal([]byte(message), &envelope) != nil {
		return "", ""
	}
	for _, schema := range cefLatestStateSchemas {
		if envelope.Payload.Schema == schema {
			return schema, envelope.CorrelationID
		}
	}
	return "", ""
}

func (p *cefPageState) isRetired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.retired
}

func (p *cefPageState) retire() {
	p.mu.Lock()
	p.retired = true
	p.pending = nil
	p.mu.Unlock()
}

// beginActivation marks the renderer inactive for a new document load. It does
// NOT drop pending snapshots: the map holds only latest-state schemas (never
// replies or commands), and the newest state is exactly what the new document
// needs. Dropping them lost gormlin.startup.state.v1 whenever it was deferred
// before CEF's initial about:blank load, leaving the shell without a
// transcript or model (2026-10-22, candidate wit13: 4 deferred, 3 replayed).
func (p *cefPageState) beginActivation() {
	p.mu.Lock()
	if !p.retired {
		p.active = false
	}
	p.mu.Unlock()
}

func cefPageChannelClosedError(kind string) error {
	return fmt.Errorf("shell: CEF PageChannel closed before %q: %w", kind, io.ErrClosedPipe)
}

func cefWindowClosing(host cefPagePoster) bool {
	select {
	case <-host.WindowClosing():
		return true
	case <-host.WindowClosed():
		return true
	default:
		return false
	}
}

func (p *cefPageState) post(host cefPagePoster, handle cef.Handle, kind, message string, receipt func(string, ...any)) error {
	return p.postIn("", host, handle, kind, message, receipt)
}

// moduleShellPoster is a host that can log the dispatch of one message under a
// named debug module (the poll module, for a routine polling reply).
type moduleShellPoster interface {
	PostShellMessageIn(handle cef.Handle, message string, module string) error
}

// postIn is post with the debug module the reply's dispatch lines log under; ""
// keeps the ordinary module.
func (p *cefPageState) postIn(module string, host cefPagePoster, handle cef.Handle, kind, message string, receipt func(string, ...any)) error {
	if schema, operationID := deferredCEFStateIdentity(kind, message); schema != "" {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.retired || cefWindowClosing(host) {
			p.retired = true
			p.pending = nil
			return cefPageChannelClosedError(kind)
		}
		if !p.active {
			p.deferStateLocked(schema, operationID, handle, message, receipt)
			return nil
		}
		if err := host.PostShellMessage(handle, message); err != nil {
			if cefWindowClosing(host) {
				p.retired = true
				p.pending = nil
				return cefPageChannelClosedError(kind)
			}
			if errors.Is(err, cef.ErrShellNotReady) {
				p.active = false
				p.deferStateLocked(schema, operationID, handle, message, receipt)
				return nil
			}
			return fmt.Errorf("shell: CEF PageChannel post %q: %w", kind, err)
		}
		slog.Debug("shell.cef.page.posted", seam.LogKeyModule, string(seam.ModuleShell),
			"kind", kind, "handle", handle)
		return nil
	}
	if p.isRetired() || cefWindowClosing(host) {
		p.retire()
		return cefPageChannelClosedError(kind)
	}
	send := func() error { return host.PostShellMessage(handle, message) }
	if poster, ok := host.(moduleShellPoster); ok && module != "" {
		send = func() error { return poster.PostShellMessageIn(handle, message, module) }
	}
	if err := send(); err != nil {
		if p.isRetired() || cefWindowClosing(host) {
			p.retire()
			return cefPageChannelClosedError(kind)
		}
		return fmt.Errorf("shell: CEF PageChannel post %q: %w", kind, err)
	}
	// Routine bridge replies are transport diagnostics, not durable operation
	// receipts. A polling page can post several per second.
	logModule := string(seam.ModuleShell)
	if module != "" {
		logModule = module
	}
	slog.Debug("shell.cef.page.posted", seam.LogKeyModule, logModule,
		"kind", kind, "handle", handle)
	return nil
}

func (p *cefPageState) deferStateLocked(schema, operationID string, handle cef.Handle, message string, receipt func(string, ...any)) {
	if p.pending == nil {
		p.pending = make(map[string]string, len(cefLatestStateSchemas))
	}
	alreadyPending := p.pending[schema] != ""
	p.pending[schema] = message
	if alreadyPending {
		slog.Debug("shell.cef.page.pending_replaced", seam.LogKeyModule,
			string(seam.ModuleShell), "schema", schema, "handle", handle)
		return
	}
	receipt("shell.cef.page.deferred", "schema", schema, "handle", handle,
		"op_id", operationID, "decision", "deferred", "cause", "renderer_not_active")
}

// flush holds the policy lock across the replay so a concurrent state update
// cannot overtake activation and then be followed by an older snapshot.
func (p *cefPageState) flush(host cefPagePoster, handle cef.Handle, receipt func(string, ...any)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.retired || cefWindowClosing(host) {
		p.retired = true
		p.pending = nil
		return cefPageChannelClosedError("state replay")
	}
	p.active = true
	pending := p.pending
	p.pending = nil
	for index, schema := range cefLatestStateSchemas {
		message := pending[schema]
		if message == "" {
			continue
		}
		if err := host.PostShellMessage(handle, message); err != nil {
			if cefWindowClosing(host) {
				p.retired = true
				p.pending = nil
				return cefPageChannelClosedError("state replay")
			}
			if p.pending == nil {
				p.pending = make(map[string]string, len(cefLatestStateSchemas))
			}
			if errors.Is(err, cef.ErrShellNotReady) {
				p.active = false
				for _, deferredSchema := range cefLatestStateSchemas[index:] {
					deferredMessage := pending[deferredSchema]
					if deferredMessage == "" {
						continue
					}
					p.pending[deferredSchema] = deferredMessage
					_, operationID := deferredCEFStateIdentity("event", deferredMessage)
					receipt("shell.cef.page.replay_deferred", "schema", deferredSchema, "handle", handle,
						"op_id", operationID, "decision", "deferred", "cause", "renderer_not_active")
				}
				return nil
			}
			for _, deferredSchema := range cefLatestStateSchemas[index:] {
				if deferredMessage := pending[deferredSchema]; deferredMessage != "" {
					p.pending[deferredSchema] = deferredMessage
				}
			}
			return fmt.Errorf("shell: CEF PageChannel state replay %q: %w", schema, err)
		}
		_, operationID := deferredCEFStateIdentity("event", message)
		receipt("shell.cef.page.replayed", "schema", schema, "handle", handle,
			"op_id", operationID, "decision", "replayed", "cause", "renderer_activated")
	}
	return nil
}
