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
	extUninstallDialogWait = 10 * time.Minute
)

var errExtensionUninstallDialogMissing = errors.New("Chrome uninstall confirmation dialog was not shown")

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
if(!state.listener){state.listener=true;document.addEventListener('click',e=>{state.click={trusted:e.isTrusted,
button:!!state.target&&e.composedPath().includes(state.target),x:e.clientX,y:e.clientY,
target:e.target?.localName||''}},true)}state.target=button;state.click=null;
return JSON.stringify({stage:'ok',x:r.left+r.width/2,y:r.top+r.height/2,width:r.width,height:r.height})})()`, nil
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

func (h *Host) clickExtensionUninstallRemove(ctx context.Context, operationID string, handle Handle, id string, x, y int32, attempt int) error {
	if err := h.MouseMoveContext(ctx, handle, x, y, 0); err != nil {
		h.log.Warn("cef.extensions.uninstall_input", "module", moduleBrowser, "receipt", true,
			"operation_id", operationID, "handle", handle, "extension_id", id,
			"outcome", "refused", "cause", "cef_browser_host_mouse_move_rejected", "error", err)
		return err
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
	if box.Stage != "ok" || math.IsNaN(box.X) || math.IsNaN(box.Y) ||
		box.X < 0 || box.Y < 0 || box.X >= extUninstallViewWidth || box.Y >= extUninstallViewHeight {
		return box, fmt.Errorf("Chrome's Remove control selector stage %q did not produce an in-view target", box.Stage)
	}
	return box, nil
}

func (h *Host) extensionUninstallDialogShown(owner C.ulonglong) (bool, error) {
	var shown C.int
	if err := h.Do(func() error {
		shown = C.int(C.shim_ext_uninstall_dialog_shown(owner))
		return nil
	}); err != nil {
		return false, err
	}
	return shown != 0, nil
}

func (h *Host) waitForExtensionUninstallDialog(ctx context.Context, owner C.ulonglong, shown bool) error {
	timeout := extUninstallDialogWait
	if shown {
		timeout = 5 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		isShown, err := h.extensionUninstallDialogShown(owner)
		if err != nil {
			return fmt.Errorf("observe Chrome uninstall confirmation: %w", err)
		}
		if isShown == shown {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			if shown {
				return errExtensionUninstallDialogMissing
			}
			return fmt.Errorf("Chrome uninstall confirmation remained open for %s", timeout)
		case <-ticker.C:
		}
	}
}
