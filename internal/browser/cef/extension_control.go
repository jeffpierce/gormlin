//go:build windows || darwin || linux

package cef

// extension_control.go -- the hidden chrome://extensions browser through which
// Gormlin drives Chrome's own extension system. chrome://extensions has
// chrome.developerPrivate and chrome.management; Go sends a script to that
// page's main world and receives one typed result per call id over the
// gormlin.ext.* process messages (shim_ext_*.c). The browser is created on the
// first extension operation and lives as long as the process.

/*
#include "shim.h"
#include "shim_ext_go.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"time"
)

const (
	extPageURL     = "chrome://extensions"
	extCallTimeout = 20 * time.Second
	extLoadTimeout = 20 * time.Second
	extMaxPending  = 64
	extMaxLoaded   = 8
	// The control page is a 1x1 window parked outside its parent's client
	// area: shown as far as Chrome is concerned (so the page is never
	// throttled as hidden) and never visible to the operator.
	extParkedAt = -32000
)

type extReply struct {
	ok      bool
	payload string
}

type extState struct {
	sem      chan struct{}
	mu       sync.Mutex
	handle   Handle
	seq      uint64
	pending  map[string]chan extReply
	loaded   map[Handle]bool
	loadErr  map[Handle]string
	loadWake chan struct{}
	onChange func()
}

var extControl = &extState{
	sem:      make(chan struct{}, 1),
	pending:  make(map[string]chan extReply),
	loaded:   make(map[Handle]bool),
	loadErr:  make(map[Handle]string),
	loadWake: make(chan struct{}, 1),
}

// extInit runs after every load of the control page: loadUnpacked requires
// developer mode, and the change listener lives in the page's document.
const extInit = `async(cb)=>{
await cb(chrome.developerPrivate,'updateProfileConfiguration',{inDeveloperMode:true});
if(!window.__gormlinExtListening){window.__gormlinExtListening=true;
chrome.developerPrivate.onItemStateChanged.addListener(()=>__gormlinExtDone('event',1,'null'));}
return null}`

// extWrap makes body, an async function expression taking the callback-API
// helper cb(object, name, ...args), report exactly once under id: ok with the
// JSON of its value, or not ok with the text of what it threw, rejected with,
// or chrome.runtime.lastError said.
func extWrap(id, body string) string {
	quoted, _ := json.Marshal(id)
	return `(()=>{const id=` + string(quoted) + `;
const msg=e=>e&&e.message?e.message:String(e);
const done=(ok,v)=>__gormlinExtDone(id,ok,v);
const cb=(o,n,...a)=>new Promise((res,rej)=>o[n](...a,r=>{const e=chrome.runtime.lastError;e?rej(new Error(e.message)):res(r)}));
try{Promise.resolve((` + body + `)(cb)).then(v=>{try{done(1,JSON.stringify(v===undefined?null:v))}catch(e){done(0,msg(e))}},e=>done(0,msg(e)))}catch(e){done(0,msg(e))}
})()`
}

// OnExtensionChange registers fn, called after every change Chrome reports to
// its extension system. fn runs on the CEF UI thread and must not block.
func (h *Host) OnExtensionChange(fn func()) {
	extControl.mu.Lock()
	extControl.onChange = fn
	extControl.mu.Unlock()
}

// ExtensionRun runs body (an async function expression, see extWrap) in the
// chrome://extensions page and returns the JSON of its value. A rejection or
// chrome.runtime.lastError comes back as Chrome's own message.
func (h *Host) ExtensionRun(ctx context.Context, body string) (string, error) {
	handle, err := h.extEnsure(ctx)
	if err != nil {
		return "", err
	}
	return h.extRun(ctx, handle, body)
}

// ExtensionChooseFolder makes the next folder chooser the control page opens
// continue with folder. The returned release disarms it.
func (h *Host) ExtensionChooseFolder(ctx context.Context, folder string) (func(), error) {
	if _, err := h.extEnsure(ctx); err != nil {
		return nil, err
	}
	units := utf16Units(folder)
	var rc int
	err := h.DoContext(ctx, func() error {
		rc = int(C.shim_ext_dialog_arm(u16ptr(units), C.int(len(units))))
		runtime.KeepAlive(units)
		return nil
	})
	if err != nil {
		return nil, err
	}
	causes := map[int]string{
		1: "the extension page is not available",
		2: "the extension folder path is empty or longer than 4096 characters",
		3: "this build cannot answer Chrome's folder chooser",
	}
	if rc != 0 {
		return nil, errors.New(causes[rc])
	}
	h.log.Debug("cef.extensions.folder_armed", "module", moduleBrowser, "managed_path", folder)
	return func() {
		_ = h.Do(func() error { C.shim_ext_dialog_disarm(); return nil })
	}, nil
}

func (h *Host) extEnsure(ctx context.Context) (Handle, error) {
	x := extControl
	select {
	case x.sem <- struct{}{}:
		defer func() { <-x.sem }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	x.mu.Lock()
	handle := x.handle
	x.mu.Unlock()
	if handle != 0 {
		if info, gone := h.RendererGone(handle); gone {
			h.extDrop(handle, "renderer_gone:"+info.StatusName())
			return 0, errors.New("the Chrome extension page crashed; try the operation again")
		}
		return handle, nil
	}
	return h.extCreate(ctx)
}

func (h *Host) extCreate(ctx context.Context) (Handle, error) {
	x := extControl
	started := time.Now()
	handle, err := h.createControlBrowser(extPageURL, Rect{X: extParkedAt, Y: extParkedAt, W: 1, H: 1})
	if err != nil {
		return 0, fmt.Errorf("starting the Chrome extension page failed: %w", err)
	}
	fail := func(cause error) (Handle, error) {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		h.extUnbind(handle)
		if err := h.Close(closeCtx, handle); err != nil {
			h.log.Warn("cef.extensions.control.close_failed", "effect", "control_page_left_open", "module", moduleBrowser,
				"handle", handle, "error", err)
		}
		return 0, cause
	}
	var rc int
	if err := h.DoContext(ctx, func() error { rc = int(C.shim_ext_bind(C.int(handle))); return nil }); err != nil {
		return fail(err)
	}
	switch rc {
	case 0:
	case 2:
		return fail(errors.New("this build's page browsers are not Chrome style, so Chrome's extension system (chrome://extensions) is unavailable"))
	default:
		return fail(errors.New("the Chrome extension page closed while starting"))
	}
	timeout := time.NewTimer(extLoadTimeout)
	defer timeout.Stop()
	for {
		x.mu.Lock()
		loaded, loadErr := x.loaded[handle], x.loadErr[handle]
		delete(x.loadErr, handle)
		x.mu.Unlock()
		if loadErr != "" {
			return fail(errors.New(loadErr))
		}
		if loaded {
			break
		}
		select {
		case <-x.loadWake:
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-timeout.C:
			h.log.Warn("cef.extensions.control.load_backstop", "effect", "extension_load_abandoned", "module", moduleBrowser,
				"handle", handle, "timeout", extLoadTimeout.String(),
				"cause", "no load end or load error was reported")
			return fail(fmt.Errorf("chrome://extensions reported neither a load nor an error within %s", extLoadTimeout))
		}
	}
	if _, err := h.extRun(ctx, handle, extInit); err != nil {
		return fail(fmt.Errorf("turning on developer mode failed: %w", err))
	}
	x.mu.Lock()
	x.handle = handle
	x.mu.Unlock()
	h.log.Info("cef.extensions.control.ready", "module", moduleBrowser, "receipt", true,
		"handle", handle, "start_ms", time.Since(started).Milliseconds())
	return handle, nil
}

func (h *Host) extRun(ctx context.Context, handle Handle, body string) (string, error) {
	x := extControl
	x.mu.Lock()
	if len(x.pending) >= extMaxPending {
		x.mu.Unlock()
		return "", fmt.Errorf("%d extension operations are already waiting on Chrome", extMaxPending)
	}
	x.seq++
	id := "c" + strconv.FormatUint(x.seq, 10)
	reply := make(chan extReply, 1)
	x.pending[id] = reply
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		delete(x.pending, id)
		x.mu.Unlock()
	}()
	idUnits, script := utf16Units(id), utf16Units(extWrap(id, body))
	var rc int
	err := h.DoContext(ctx, func() error {
		rc = int(C.shim_ext_run(u16ptr(idUnits), C.int(len(idUnits)), u16ptr(script), C.int(len(script))))
		runtime.KeepAlive(idUnits)
		runtime.KeepAlive(script)
		return nil
	})
	if err != nil {
		return "", err
	}
	switch rc {
	case 0:
	case 1:
		h.extDrop(handle, "run_unavailable")
		return "", errors.New("the Chrome extension page is gone; try the operation again")
	case 3:
		h.extDrop(handle, "control_page_navigated_away")
		return "", errors.New("the Chrome extension page navigated away; try the operation again")
	default:
		return "", errors.New("the extension script is empty or too large to send to Chrome")
	}
	timer := time.NewTimer(extCallTimeout)
	defer timer.Stop()
	select {
	case r := <-reply:
		if !r.ok {
			if r.payload == "" {
				return "", errors.New("Chrome reported an error without text")
			}
			return "", errors.New(r.payload)
		}
		return r.payload, nil
	case <-ctx.Done():
		return "", ctx.Err()
	case <-timer.C:
		return "", fmt.Errorf("Chrome did not answer within %s", extCallTimeout)
	}
}
