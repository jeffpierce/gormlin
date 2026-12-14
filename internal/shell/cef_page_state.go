//go:build windows || darwin || linux

package shell

import (
	"context"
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
	// loads counts main-frame load starts. The load-end replay names the load it
	// belongs to, so a replay for an older document never reactivates a newer one.
	loads uint64
}

type cefPagePoster interface {
	PostShellMessage(ctx context.Context, handle cef.Handle, message string, module seam.ModuleName) error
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
		Payload struct {
			Schema        string `json:"schema_version"`
			CorrelationID string `json:"correlation_id"`
		} `json:"payload"`
	}
	if json.Unmarshal([]byte(message), &envelope) != nil {
		return "", ""
	}
	for _, schema := range cefLatestStateSchemas {
		if envelope.Payload.Schema == schema {
			return schema, envelope.Payload.CorrelationID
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
		p.loads++
	}
	p.mu.Unlock()
}

// loadGeneration is the number of the latest main-frame load start.
func (p *cefPageState) loadGeneration() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loads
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

// post sends one page message. module is the debug module its dispatch lines
// log under; ctx says whether its caller posts it again if it fails (a try,
// diag.WithRetry), as a retained state push or a startup repost does. Latest
// state the renderer refuses as not active yet is held here and replayed on
// activation, so that refusal alone is retried (cef.RetryNotReady); any other
// failure goes back to its producer, nothing here posts it again, and the
// dispatch line and the producer's own line report it as before.
func (p *cefPageState) post(ctx context.Context, module seam.ModuleName, host cefPagePoster, handle cef.Handle, kind, message string, receipt func(string, ...any)) error {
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
		// Active with this schema still held: a replay refused it for a reason
		// other than not-ready (flushLocked). This newer state supersedes it,
		// so the next load or activation never replays the older one over it.
		if held := p.pending[schema]; held != "" {
			delete(p.pending, schema)
			_, heldID := deferredCEFStateIdentity(kind, held)
			receipt("shell.cef.page.held_superseded", "schema", schema, "handle", handle, "op_id", operationID,
				"held_op_id", heldID, "decision", "older_held_state_dropped", "cause", "newer_post_of_same_schema")
		}
		if err := host.PostShellMessage(cef.RetryNotReady(ctx), handle, message, seam.ModuleBrowser); err != nil {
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
	if err := host.PostShellMessage(ctx, handle, message, module); err != nil {
		if p.isRetired() || cefWindowClosing(host) {
			p.retire()
			return cefPageChannelClosedError(kind)
		}
		return fmt.Errorf("shell: CEF PageChannel post %q: %w", kind, err)
	}
	// Routine bridge replies are transport diagnostics, not durable operation
	// receipts. A polling page can post several per second.
	logModule := string(seam.ModuleShell)
	if module == seam.ModulePoll {
		logModule = string(module)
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
	return p.flushLocked(host, handle, receipt)
}

// flushForLoad replays held state when main-frame load number load finished.
// The renderer's activation callback and the page's load events arrive on
// separate streams: an activation can run before a late load start, which then
// left the shell inactive with nothing to activate it again, and every later
// browser state stayed parked (gormlin_bugs:469). The load that finished last
// replays; a load superseded by a newer start does not. A renderer that is not
// ready yet answers ErrShellNotReady and the state stays held for activation.
func (p *cefPageState) flushForLoad(load uint64, host cefPagePoster, handle cef.Handle, receipt func(string, ...any)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loads != load {
		slog.Debug("shell.cef.page.load_replay_superseded", seam.LogKeyModule, string(seam.ModuleShell),
			"handle", handle, "load", load, "current_load", p.loads)
		return nil
	}
	return p.flushLocked(host, handle, receipt)
}

func (p *cefPageState) flushLocked(host cefPagePoster, handle cef.Handle, receipt func(string, ...any)) error {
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
		// A not-ready refusal is held for the renderer's activation, which
		// replays it: that refusal alone is retried (cef.RetryNotReady). Any
		// other refusal is no retried try: nothing replays it unless another
		// load or activation comes, so it goes back to the caller, which logs
		// it as an ERROR with its cause, and its dispatch line keeps its WARN.
		if err := host.PostShellMessage(cef.RetryNotReady(context.Background()), handle, message, seam.ModuleBrowser); err != nil {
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
