//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

type siteWorkerRequest struct {
	handle Handle
	done   chan error
}

var siteWorkerSequence atomic.Int32
var siteWorkerRequests = struct {
	sync.Mutex
	byID map[int32]*siteWorkerRequest
}{byID: make(map[int32]*siteWorkerRequest)}

// SetServiceWorkerBypass controls only this browser's network interception.
// Agent-driven tabs bypass workers so their requests retain CEF browser
// attribution and pass through the configured site policy.
func (h *Host) SetServiceWorkerBypass(ctx context.Context, handle Handle, bypass bool) error {
	if h == nil || handle <= 0 {
		return errors.New("cef: site worker policy unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id := siteWorkerSequence.Add(1) + 0x60000000
	if id <= 0 {
		return errors.New("cef: site worker request id exhausted")
	}
	request := &siteWorkerRequest{handle: handle, done: make(chan error, 1)}
	siteWorkerRequests.Lock()
	siteWorkerRequests.byID[id] = request
	siteWorkerRequests.Unlock()
	defer func() {
		siteWorkerRequests.Lock()
		delete(siteWorkerRequests.byID, id)
		siteWorkerRequests.Unlock()
	}()

	var refused C.int
	if err := h.DoContext(ctx, func() error {
		value := C.int(0)
		if bypass {
			value = 1
		}
		refused = C.shim_site_worker_bypass(C.int(handle), C.int(id), value)
		return nil
	}); err != nil {
		return err
	}
	if refused != 0 {
		return errors.New("cef: site worker bypass submission refused")
	}
	select {
	case err := <-request.done:
		if err != nil {
			h.log.Warn("cef.site_worker_bypass", "module", moduleBrowser, "receipt", true,
				"handle", handle, "request_id", id, "bypass", bypass, "cause", "method_rejected", "error", err.Error())
			return err
		}
		h.log.Info("cef.site_worker_bypass", "module", moduleBrowser, "receipt", true,
			"handle", handle, "request_id", id, "bypass", bypass, "cause", "agent_tab_policy")
		return err
	case <-ctx.Done():
		h.log.Warn("cef.site_worker_bypass", "module", moduleBrowser, "receipt", true,
			"handle", handle, "request_id", id, "bypass", bypass, "cause", "request_context_ended", "error", ctx.Err().Error())
		return ctx.Err()
	case <-h.doneCh:
		return ErrHostClosed
	}
}

//export goCefSiteWorkerBypassResult
func goCefSiteWorkerBypassResult(handle, requestID, success C.int) {
	id := int32(requestID)
	siteWorkerRequests.Lock()
	request := siteWorkerRequests.byID[id]
	if request != nil && request.handle == Handle(handle) {
		delete(siteWorkerRequests.byID, id)
	}
	siteWorkerRequests.Unlock()
	if request == nil || request.handle != Handle(handle) {
		return
	}
	if success == 0 {
		request.done <- errors.New("cef: site worker bypass rejected")
	} else {
		request.done <- nil
	}
}
