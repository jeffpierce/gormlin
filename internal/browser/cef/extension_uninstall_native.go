//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_ext_uninstall.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

const (
	extUninstallViewWidth  = 1024
	extUninstallViewHeight = 768
)

var extUninstallDialogWait = 10 * time.Minute

var errExtensionUninstallDialogMissing = errors.New("Chrome uninstall confirmation dialog was not shown")

const extUninstallNoticeElementsScript = `(()=>{const notices=[];const visit=r=>{for(const e of r.querySelectorAll('*')){if(e.matches?.('[role="alert"],[role="status"],cr-toast,.cr-toast,#toast')){const text=(e.innerText||e.textContent||'').trim();if(text)notices.push({role:e.getAttribute('role')||e.localName,text})}if(e.shadowRoot)visit(e.shadowRoot)}};visit(document);return JSON.stringify(notices)})()`

type extUninstallGeometry struct {
	Stage  string  `json:"stage"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func extUninstallGeometryScript(id string) (string, error) {
	quoted, err := json.Marshal(id)
	if err != nil {
		return "", err
	}
	return `(()=>{const id=` + string(quoted) + `;const items=[];const visit=root=>{
for(const e of root.querySelectorAll('*')){if(e.localName==='extensions-item')items.push(e);if(e.shadowRoot)visit(e.shadowRoot)}};
visit(document);const item=items.find(e=>e.id===id||e.getAttribute('data-id')===id);
if(!item)return JSON.stringify({stage:'extension_item_missing'});
const button=item.shadowRoot?.querySelector('#removeButton');
if(!button)return JSON.stringify({stage:'remove_button_missing'});
const r=button.getBoundingClientRect();
if(!r.width||!r.height||button.disabled||r.right<=0||r.bottom<=0||r.left>=innerWidth||r.top>=innerHeight)
return JSON.stringify({stage:'remove_button_not_visible'});
const state=window.__gormlinExtUninstallClickState??(window.__gormlinExtUninstallClickState={target:null,click:null,listener:false});
if(!state.listener){state.listener=true;document.addEventListener('click',e=>{const notices=[];const visit=r=>{for(const n of r.querySelectorAll('*')){if(n.matches?.('[role="alert"],[role="status"],cr-toast,.cr-toast,#toast')){const text=(n.innerText||n.textContent||'').trim();if(text)notices.push({node:n,role:n.getAttribute('role')||n.localName,text})}if(n.shadowRoot)visit(n.shadowRoot)}};visit(document);state.notices=notices;state.click={trusted:e.isTrusted,
button:!!state.target&&e.composedPath().includes(state.target),x:e.clientX,y:e.clientY,
target:e.target?.localName||''}},true)}state.target=button;state.click=null;
return JSON.stringify({stage:'ok',x:r.left+r.width/2,y:r.top+r.height/2,width:r.width,height:r.height})})()`, nil
}

func extUninstallClickPoint(box extUninstallGeometry) (int32, int32, error) {
	if box.Stage != "ok" || math.IsNaN(box.X) || math.IsNaN(box.Y) ||
		math.IsInf(box.X, 0) || math.IsInf(box.Y, 0) || box.X < 0 || box.Y < 0 ||
		box.X >= extUninstallViewWidth || box.Y >= extUninstallViewHeight ||
		box.Width <= 0 || box.Height <= 0 || math.IsNaN(box.Width) || math.IsNaN(box.Height) {
		return 0, 0, fmt.Errorf("Chrome's Remove selector stage %q did not produce a valid in-view target", box.Stage)
	}
	return int32(math.Round(box.X)), int32(math.Round(box.Y)), nil
}

type extUninstallClickWitness struct {
	Trusted bool    `json:"trusted"`
	Button  bool    `json:"button"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Target  string  `json:"target"`
}

func extUninstallClickObservationCause(observed bool, witness extUninstallClickWitness, err error) string {
	if err != nil {
		return "click_observation_failed"
	}
	if !observed {
		return "trusted_click_event_not_observed"
	}
	if !witness.Trusted {
		return "click_was_not_trusted"
	}
	if !witness.Button {
		return "trusted_click_missed_remove_button"
	}
	return "trusted_click_hit_remove_button"
}

func (h *Host) clickExtensionUninstallRemove(ctx context.Context, operationID string, handle Handle, id string, owner C.ulonglong, native *C.shim_ext_uninstall_t, x, y int32, attempt int) error {
	if err := h.MouseMoveContext(ctx, handle, x, y, 0); err != nil {
		h.log.Warn("cef.extensions.uninstall_input", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"outcome", "refused", "cause", "cef_browser_host_mouse_move_rejected", "error", err)
		return err
	}
	if err := h.Do(func() error {
		C.shim_ext_uninstall_snapshot_popups(owner, native)
		return nil
	}); err != nil {
		return fmt.Errorf("snapshot Chrome owned popups before Remove click: %w", err)
	}
	if native.popup_snapshot_overflow != 0 {
		return fmt.Errorf("refuse Remove click: visible owned popup snapshot overflowed")
	}
	if err := h.ClickContext(ctx, handle, x, y, 0, 1, 0); err != nil {
		h.log.Warn("cef.extensions.uninstall_input", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"outcome", "refused", "cause", "cef_browser_host_click_rejected", "error", err)
		return err
	}
	h.log.Info("cef.extensions.uninstall_click_sent", "module", moduleBrowser, "receipt", true,
		"operation_id", operationID, "handle", handle, "extension_id", id, "x", x, "y", y,
		"attempt", attempt, "input_route", "cef_host_click_context_trusted")
	return nil
}

func (h *Host) readExtensionUninstallClickWitness(ctx context.Context, handle Handle) (extUninstallClickWitness, bool, error) {
	result, err := h.ReadContextEval(ctx, handle, nil,
		`JSON.stringify(window.__gormlinExtUninstallClickState?.click??null)`)
	if err != nil {
		return extUninstallClickWitness{}, false, err
	}
	if result.Value == "null" || result.Value == "" {
		return extUninstallClickWitness{}, false, nil
	}
	var witness extUninstallClickWitness
	if err := json.Unmarshal([]byte(result.Value), &witness); err != nil {
		return extUninstallClickWitness{}, false, fmt.Errorf("decode Remove click observation: %w", err)
	}
	return witness, true, nil
}

func extUninstallPresenceScript(id string) (string, error) {
	quoted, err := json.Marshal(id)
	if err != nil {
		return "", err
	}
	return `(()=>{const id=` + string(quoted) + `;const items=[];const visit=root=>{
for(const e of root.querySelectorAll('*')){if(e.localName==='extensions-item')items.push(e);if(e.shadowRoot)visit(e.shadowRoot)}};
visit(document);return JSON.stringify({found:items.some(e=>e.id===id||e.getAttribute('data-id')===id)})})()`, nil
}

const extUninstallDialogScript = `(()=>{const seen=[];const visit=r=>{for(const e of r.querySelectorAll('*')){if(e.matches?.('[role="dialog"],cr-dialog'))seen.push(e);if(e.shadowRoot)visit(e.shadowRoot)}};visit(document);const d=seen.find(e=>e.open===true||e.hasAttribute('open')||e.getAttribute('aria-hidden')==='false');return JSON.stringify({shown:!!d,text:d?.innerText||''})})()`

func extUninstallOutcomeScript(id string) (string, error) {
	quoted, err := json.Marshal(id)
	if err != nil {
		return "", err
	}
	return `(()=>{const id=` + string(quoted) + `;const notices=[];const visit=r=>{for(const e of r.querySelectorAll('*')){if(e.matches?.('[role="alert"],[role="status"],cr-toast,.cr-toast,#toast')){const text=(e.innerText||e.textContent||'').trim();if(text)notices.push({node:e,role:e.getAttribute('role')||e.localName,text})}if(e.shadowRoot)visit(e.shadowRoot)}};visit(document);const before=window.__gormlinExtUninstallClickState?.notices||[];const fresh=notices.filter(n=>!before.some(b=>b.node===n.node&&b.role===n.role&&b.text===n.text));window.__gormlinUninstallOutcome=null;try{chrome.management.getAll(items=>{const error=chrome.runtime.lastError;window.__gormlinUninstallOutcome={found:items.some(x=>x.id===id),notice:fresh.map(n=>n.text).join(' ').slice(0,1000),error:error?.message||''}})}catch(e){return JSON.stringify({error:String(e)})}return JSON.stringify({pending:true})})()`, nil
}

const extUninstallNoticeScript = `(()=>{const found=[];const visit=r=>{for(const e of r.querySelectorAll('*')){if(e.matches?.('[role="alert"],[role="status"],cr-toast,.cr-toast,#toast')){const text=(e.innerText||e.textContent||'').trim();if(text)found.push({node:e,role:e.getAttribute('role')||e.localName,text})}if(e.shadowRoot)visit(e.shadowRoot)}};visit(document);const before=window.__gormlinExtUninstallClickState?.notices||[];return JSON.stringify(found.filter(n=>!before.some(b=>b.node===n.node&&b.role===n.role&&b.text===n.text)).map(n=>n.text).join(' ').slice(0,1000))})()`

func (h *Host) readExtensionUninstallNotice(ctx context.Context, handle Handle) (string, error) {
	result, err := h.ReadContextEval(ctx, handle, nil, extUninstallNoticeScript)
	if err != nil {
		return "", err
	}
	var notice string
	if err := json.Unmarshal([]byte(result.Value), &notice); err != nil {
		return "", err
	}
	return notice, nil
}

func (h *Host) waitForExtensionUninstallOutcome(ctx context.Context, handle Handle, id string) (bool, string, error) {
	start, err := extUninstallOutcomeScript(id)
	if err != nil {
		return false, "", err
	}
	if _, err := h.ReadContextEval(ctx, handle, nil, start); err != nil {
		return false, "", err
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result, err := h.ReadContextEval(ctx, handle, nil, `JSON.stringify(window.__gormlinUninstallOutcome??null)`)
		if err != nil {
			return false, "", err
		}
		if result.Value != "null" {
			var state struct {
				Pending bool   `json:"pending"`
				Found   bool   `json:"found"`
				Notice  string `json:"notice"`
				Error   string `json:"error"`
			}
			if err := json.Unmarshal([]byte(result.Value), &state); err != nil {
				return false, "", err
			}
			if state.Error != "" {
				return false, "", fmt.Errorf("Chrome extension management state: %s", state.Error)
			}
			if !state.Pending {
				return state.Found, state.Notice, nil
			}
		}
		select {
		case <-ctx.Done():
			return false, "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return false, "", errors.New("Chrome extension state remained ambiguous for 5s")
}

func (h *Host) readExtensionUninstallGeometry(ctx context.Context, handle Handle, id string) (extUninstallGeometry, error) {
	script, err := extUninstallGeometryScript(id)
	if err != nil {
		return extUninstallGeometry{}, err
	}
	result, err := h.ReadContextEval(ctx, handle, nil, script)
	if err != nil {
		return extUninstallGeometry{}, fmt.Errorf("read Remove control geometry: %w", err)
	}
	var box extUninstallGeometry
	if err := json.Unmarshal([]byte(result.Value), &box); err != nil {
		return extUninstallGeometry{}, fmt.Errorf("decode Remove control geometry: %w", err)
	}
	if _, _, err := extUninstallClickPoint(box); err != nil {
		return box, err
	}
	return box, nil
}

func (h *Host) extensionUninstallDialogShown(ctx context.Context, handle Handle, owner C.ulonglong, native *C.shim_ext_uninstall_t) (bool, string, error) {
	var shown C.int
	before := native.dialog
	if err := h.Do(func() error {
		shown = C.int(C.shim_ext_uninstall_dialog_shown(owner, native))
		return nil
	}); err != nil {
		return false, "", err
	}
	if err := h.logExtensionUninstallDialogIdentity(handle, native, before, shown); err != nil {
		return false, "", err
	}
	if shown > 0 {
		return true, "native_owned_dialog", nil
	}
	state, err := h.ReadContextEval(ctx, handle, nil, extUninstallDialogScript)
	if err != nil {
		return false, "", err
	}
	var page struct {
		Shown bool `json:"shown"`
	}
	if err := json.Unmarshal([]byte(state.Value), &page); err != nil {
		return false, "", err
	}
	if page.Shown {
		native.dialog_settled = 1 // a renderer dialog: no native popup is the confirmation
		return true, "renderer_dialog", nil
	}
	return false, "", nil
}

func (h *Host) waitForExtensionUninstallDialog(ctx context.Context, handle Handle, owner C.ulonglong, native *C.shim_ext_uninstall_t, shown bool) (string, error) {
	timeout := extUninstallDialogWait
	if shown {
		timeout = 5 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		isShown, source, err := h.extensionUninstallDialogShown(ctx, handle, owner, native)
		if err != nil {
			return "", fmt.Errorf("observe Chrome uninstall confirmation: %w", err)
		}
		if isShown == shown {
			if shown {
				return source, nil
			}
			return "", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-timer.C:
			if shown {
				return "", errExtensionUninstallDialogMissing
			}
			return "", fmt.Errorf("Chrome uninstall confirmation remained open for %s", timeout)
		case <-ticker.C:
		}
	}
}
