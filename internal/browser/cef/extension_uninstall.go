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
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const extUninstallTimeout = 10 * time.Minute

var (
	extUninstallSeq     atomic.Uint32
	extUninstallReplies sync.Map // CDP message id -> chan extUninstallReply
	extUninstallBusy    atomic.Bool
)

type extUninstallReply struct {
	success bool
	payload string
}

// ExtensionUninstall is the sole gesture-bearing extension operation. The
// shell bridge supplies the id and Chrome collects the native confirmation.
func (h *Host) ExtensionUninstall(ctx context.Context, id string) (bool, error) {
	switch runtime.GOOS {
	case "linux":
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_unsupported_linux",
			"Removing extensions is not supported on Linux yet: Chrome's confirmation dialog cannot be attached to the Gormlin window here.")
	case "darwin":
		return false, h.extensionUninstallRefusal(id, "extension_uninstall_unsupported_macos",
			"Removing extensions is not supported on macOS yet")
	}
	if !extUninstallBusy.CompareAndSwap(false, true) {
		return false, errors.New("Chrome is already asking whether to remove an extension")
	}
	defer extUninstallBusy.Store(false)
	handle, err := h.extEnsure(ctx)
	if err != nil {
		return false, err
	}

	// Private ids on the control target, distinct from branding's 0x50000000 range.
	messageID := int(0x60000000 + extUninstallSeq.Add(1))
	request, err := extUninstallRequest(messageID, id)
	if err != nil {
		return false, err
	}
	replies := make(chan extUninstallReply, 1)
	extUninstallReplies.Store(messageID, replies)
	defer extUninstallReplies.Delete(messageID)

	var native C.shim_ext_uninstall_t
	// Wait for the native start to settle even if ctx is cancelled. Once started, the
	// operation owns a dialog and its observer and must tear them down.
	start := h.enqueueDispatch(ctx, DispatchOrdinary, nil, func() error {
		owner := C.ulonglong(h.opts.ParentHWND)
		if h.views {
			owner = C.shim_views_window_handle()
		}
		cause := C.shim_ext_uninstall_begin(C.int(handle), owner, C.int(messageID),
			unsafe.Pointer(&request[0]), C.size_t(len(request)), &native)
		runtime.KeepAlive(request)
		if cause != nil {
			if native.restore_failed != 0 {
				h.log.Warn("cef.extensions.uninstall_cleanup_failed", "module", moduleBrowser,
					"handle", handle, "cause", "could not park the extension control window")
			}
			message := C.GoString(cause)
			switch native.anchor_failure {
			case C.SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE:
				return h.extensionUninstallRefusal(id, "main_window_not_visible", message)
			case C.SHIM_EXT_UNINSTALL_ANCHOR_FAILED:
				return h.extensionUninstallRefusal(id, "extension_uninstall_anchor_unavailable", message)
			}
			return errors.New(message)
		}
		h.log.Info("cef.extensions.uninstall_requested", "module", moduleBrowser, "receipt", true,
			"handle", handle, "extension_id", id, "cdp_message_id", messageID, "owner", uint64(owner),
			"user_gesture", true, "profile_dark", native.dark != 0)
		return nil
	})
	if _, err := start.Wait(context.Background()); err != nil {
		return false, err
	}
	defer h.finishExtensionUninstall(handle, &native)

	timer := time.NewTimer(extUninstallTimeout)
	defer timer.Stop()
	select {
	case reply := <-replies:
		return extUninstallOutcome(id, reply)
	case <-ctx.Done():
		if reply, ready := takeUninstallReply(replies); ready {
			return extUninstallOutcome(id, reply)
		}
		h.extDrop(handle, "uninstall_context_cancelled")
		return false, ctx.Err()
	case <-timer.C:
		if reply, ready := takeUninstallReply(replies); ready {
			return extUninstallOutcome(id, reply)
		}
		h.extDrop(handle, "uninstall_confirmation_timed_out")
		return false, errors.New("Chrome did not finish the extension removal within ten minutes")
	}
}

func (h *Host) extensionUninstallRefusal(id, cause, message string) error {
	h.log.Warn("cef.extensions.uninstall_refused", "module", moduleBrowser, "receipt", true,
		"extension_id", id, "platform", runtime.GOOS, "cause", cause, "error", message)
	return seam.TypedError{Code: seam.CodeBrowserExtensionRefused, Message: message,
		CauseType:       seam.RefusalDependencyUnavailable,
		UnderlyingCause: seam.UnderlyingCause{Source: "cef.extensions.uninstall", Type: cause}}
}

// If confirmation and the deadline raced, prefer the effect Chrome reported
// so that the authority can still remove its managed copy.
func takeUninstallReply(replies <-chan extUninstallReply) (extUninstallReply, bool) {
	select {
	case reply := <-replies:
		return reply, true
	default:
		return extUninstallReply{}, false
	}
}

func (h *Host) finishExtensionUninstall(handle Handle, native *C.shim_ext_uninstall_t) {
	if err := h.Do(func() error {
		C.shim_ext_uninstall_end(C.int(handle), native)
		if native.restore_failed != 0 {
			return errors.New("could not park the extension control window")
		}
		return nil
	}); err != nil {
		h.log.Warn("cef.extensions.uninstall_cleanup_failed", "module", moduleBrowser,
			"handle", handle, "error", err)
	}
}

//export goCefExtUninstallResult
func goCefExtUninstallResult(messageID, success C.int, payload *C.char, size C.int) {
	if waiting, ok := extUninstallReplies.Load(int(messageID)); ok {
		select {
		case waiting.(chan extUninstallReply) <- extUninstallReply{success != 0, C.GoStringN(payload, size)}:
		default:
		}
	}
}

type extUninstallParams struct {
	Expression    string `json:"expression"`
	UserGesture   bool   `json:"userGesture"`
	AwaitPromise  bool   `json:"awaitPromise"`
	ReturnByValue bool   `json:"returnByValue"`
}

func extUninstallRequest(messageID int, id string) ([]byte, error) {
	// Defend the target again inside the evaluation in case the document
	// changed between the native frame check and the DevTools dispatch.
	expression := fmt.Sprintf(`(() => {
		if (location.protocol !== "chrome:" || location.hostname !== "extensions") {
			throw new Error("The Chrome extension page navigated away.");
		}
		return new Promise(resolve => {
			chrome.management.uninstall(%q, {showConfirmDialog: true}, () => {
				resolve({error: chrome.runtime.lastError?.message ?? ""});
			});
		});
	})()`, id)
	return json.Marshal(struct {
		ID     int                `json:"id"`
		Method string             `json:"method"`
		Params extUninstallParams `json:"params"`
	}{messageID, "Runtime.evaluate", extUninstallParams{expression, true, true, true}})
}

func extUninstallOutcome(id string, reply extUninstallReply) (bool, error) {
	var result struct {
		Message string `json:"message"`
		Result  struct {
			Value *struct {
				Error *string `json:"error"`
			} `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal([]byte(reply.payload), &result); err != nil {
		return false, fmt.Errorf("Chrome returned an unreadable uninstall result: %w", err)
	}
	if !reply.success {
		return false, chromeUninstallRefused(result.Message)
	}
	if result.Exception != nil {
		message := result.Exception.Exception.Description
		if message == "" {
			message = result.Exception.Text
		}
		return false, chromeUninstallRefused(message)
	}
	if result.Result.Value == nil || result.Result.Value.Error == nil {
		return false, errors.New("Chrome returned no uninstall outcome")
	}
	message := *result.Result.Value.Error
	switch message {
	case "":
		return false, nil
	// Chromium 158 management_api_constants.h, kUninstallCanceledError.
	case "Extension " + id + " uninstall canceled by user.":
		return true, nil
	default:
		return false, chromeUninstallRefused(message)
	}
}

func chromeUninstallRefused(message string) error {
	if message == "" {
		message = "Chrome refused the uninstall request without a reason"
	}
	return seam.TypedError{Code: seam.CodeBrowserExtensionRefused, Message: message,
		CauseType:       seam.RefusalContentRefused,
		UnderlyingCause: seam.UnderlyingCause{Source: "chrome.management.uninstall", Type: "chrome_uninstall_refused"}}
}
