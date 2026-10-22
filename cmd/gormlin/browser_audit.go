package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type auditScope struct {
	handle           cef.Handle
	tabID            string
	targetID         string
	generation       uint64
	revision         uint64
	documentRevision uint64
}

// axe-core allows one run at a time in a page. The host serializes audit
// requests so two tool calls cannot race to replace its working state.
var axeAuditGate = make(chan struct{}, 1)

func (d cefDOM) currentAuditScope() (auditScope, error) {
	if d.wiring == nil || d.hostAdapter == nil || d.hostAdapter.host == nil {
		return auditScope{}, fmt.Errorf("browser audit: active browser wiring unavailable")
	}
	d.wiring.mu.Lock()
	s := auditScope{handle: d.wiring.activeHandle, tabID: d.wiring.activeTabID,
		targetID: d.wiring.targetID, generation: d.wiring.generation,
		revision:         d.wiring.observation.Revision,
		documentRevision: d.wiring.observation.DocumentRevision}
	d.wiring.mu.Unlock()
	if s.handle <= 0 || s.tabID == "" {
		return auditScope{}, &dom.NativeReadError{Code: "unavailable"}
	}
	return s, nil
}

func (d cefDOM) auditScopeUnchanged(before auditScope) bool {
	after, err := d.currentAuditScope()
	return err == nil && after.handle == before.handle && after.tabID == before.tabID &&
		after.targetID == before.targetID && after.generation == before.generation &&
		after.documentRevision == before.documentRevision
}

// ReadAxeAudit runs bundled axe in the current CEF main-frame context. The
// page controls its DOM and can interfere with same-world script state, so the
// result is framed as untrusted observed content by the browser tool family.
func (d cefDOM) ReadAxeAudit(ctx context.Context, expected *seam.BrowserReadContext) (dom.AxeAuditRead, error) {
	scope, err := d.currentAuditScope()
	if err != nil {
		return dom.AxeAuditRead{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	select {
	case axeAuditGate <- struct{}{}:
		defer func() { <-axeAuditGate }()
	case <-ctx.Done():
		return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "timeout"}
	}
	ctx = withBrowserTarget(ctx, browserTargetBinding{handle: scope.handle,
		targetID: scope.targetID, generation: scope.generation})
	beforeRaw, nativeContext, err := d.hostAdapter.nativeRead(ctx, expected, axPageMetadata)
	if err != nil {
		return dom.AxeAuditRead{}, err
	}
	var before axPage
	if json.Unmarshal([]byte(beforeRaw), &before) != nil || before.URL == "" {
		return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "result_type"}
	}
	if !d.auditScopeUnchanged(scope) {
		return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return dom.AxeAuditRead{}, err
	}
	key, _ := json.Marshal("__gormlin_a11y_" + hex.EncodeToString(nonce[:]))
	startScript := dom.AxeSource + "\n;" + fmt.Sprintf(auditStartScript, string(key))
	started, err := d.hostAdapter.host.ReadBundledScriptEval(ctx, scope.handle, &nativeContext, startScript)
	if err != nil {
		return dom.AxeAuditRead{}, err
	}
	if started.Context != nativeContext || started.Value != dom.AxeVersion {
		return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "result_type"}
	}
	slog.InfoContext(ctx, "browser axe audit started", "module", "browser", "receipt", true,
		"request_id", started.RequestID, "tab_id", scope.tabID, "document_revision", scope.documentRevision,
		"browser_id", nativeContext.BrowserID, "axe_version", dom.AxeVersion)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	pollScript := fmt.Sprintf(auditPollScript, string(key))
	for {
		select {
		case <-ctx.Done():
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "timeout"}
		case <-ticker.C:
		}
		if !d.auditScopeUnchanged(scope) {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "stale_context"}
		}
		raw, observed, err := d.hostAdapter.nativeRead(ctx, &nativeContext, pollScript)
		if err != nil {
			return dom.AxeAuditRead{}, err
		}
		if observed != nativeContext {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "stale_context"}
		}
		var state auditPollState
		if json.Unmarshal([]byte(raw), &state) != nil {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "result_type"}
		}
		if state.Status == "running" {
			continue
		}
		if state.Status != "done" || state.Version != dom.AxeVersion || state.Result == nil {
			code := "audit_failed"
			if state.Status == "missing" || state.Status == "replaced" {
				code = "stale_context"
			}
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: code}
		}
		afterRaw, afterContext, err := d.hostAdapter.nativeRead(ctx, &nativeContext, axPageMetadata)
		if err != nil {
			return dom.AxeAuditRead{}, err
		}
		var after axPage
		if json.Unmarshal([]byte(afterRaw), &after) != nil || afterContext != nativeContext ||
			before.URL != state.Result.URL || after.URL != before.URL {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "stale_context"}
		}
		if !d.auditScopeUnchanged(scope) {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "stale_context"}
		}
		settledScope, err := d.currentAuditScope()
		if err != nil {
			return dom.AxeAuditRead{}, err
		}
		if settledScope.handle != scope.handle || settledScope.tabID != scope.tabID ||
			settledScope.targetID != scope.targetID || settledScope.generation != scope.generation ||
			settledScope.documentRevision != scope.documentRevision {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "stale_context"}
		}
		result := *state.Result
		result.Context, result.AxeVersion = nativeContext, state.Version
		result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
		result.TabID, result.TargetID, result.Generation = scope.tabID, scope.targetID, scope.generation
		result.Revision, result.StartRevision = settledScope.revision, scope.revision
		result.DocumentRevision = scope.documentRevision
		if result.Violations == nil || result.Incomplete == nil || result.URL == "" {
			return dom.AxeAuditRead{}, &dom.NativeReadError{Code: "result_type"}
		}
		slog.InfoContext(ctx, "browser axe audit observed", "module", "browser", "receipt", true,
			"tab_id", scope.tabID, "document_revision", scope.documentRevision,
			"violation_count", result.ViolationCount, "incomplete_count", result.IncompleteCount,
			"truncated", result.Truncated)
		return result, nil
	}
}

type auditPollState struct {
	Status  string            `json:"status"`
	Version string            `json:"version"`
	Result  *dom.AxeAuditRead `json:"result"`
}

const auditStartScript = `(function(){
var key=%s;
if(!window.axe || window.axe.version!=="4.13.0" || typeof window.axe.run!=="function") return "invalid_axe";
var slot={status:"running",version:window.axe.version,result:null,document:document};
window[key]=slot;
var clipped=false;
var trim=function(v,n){var s=String(v==null?"":v);if(s.length>n)clipped=true;return s.slice(0,n)};
var nodes=function(items){return (items||[]).slice(0,2).map(function(n){if((n.target||[]).length>2)clipped=true;return {html:trim(n.html,200),target:(n.target||[]).slice(0,2).map(function(t){return trim(t,200)}),failure_summary:trim(n.failureSummary,300)}})};
var findings=function(items){return (items||[]).slice(0,10).map(function(f){return {id:trim(f.id,100),impact:trim(f.impact,40),description:trim(f.description,240),help:trim(f.help,240),help_url:trim(f.helpUrl,400),nodes:nodes(f.nodes),node_count:(f.nodes||[]).length}})};
try {window.axe.run(document,{iframes:false,resultTypes:["violations","incomplete"]}).then(function(r){
var v=r.violations||[],i=r.incomplete||[];
slot.result={url:trim(location.href,4096),title:trim(document.title,512),violations:findings(v),incomplete:findings(i),violation_count:v.length,incomplete_count:i.length,truncated:clipped||v.length>10||i.length>10||v.some(function(x){return x.nodes.length>2})||i.some(function(x){return x.nodes.length>2})};
slot.status="done";
},function(e){slot.status="failed:"+trim(e&&e.message,120)});
} catch(e){slot.status="failed:"+trim(e&&e.message,120)}
return slot.version;
})()`

const auditPollScript = `(function(){var slot=window[%s];return JSON.stringify(slot?{status:slot.document===document?slot.status:"replaced",version:slot.version,result:slot.result}:{status:"missing"});})()`
