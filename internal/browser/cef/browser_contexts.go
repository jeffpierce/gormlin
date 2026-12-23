//go:build windows || darwin || linux

package cef

/*
#include <stdint.h>
#include "shim.h"
#include "shim_ext_go.h"
#include "shim_context_kind.h"

// Forward HWND as an integer; the native shim owns the pointer conversion.
static int create_content_hwnd(unsigned long long parent, int x, int y,
                               int w, int h, const unsigned short* url, int n) {
  return shim_create_browser((void*)(uintptr_t)parent, x, y, w, h, url, n);
}
static int create_secure_hwnd(unsigned long long parent, int x, int y,
                              int w, int h, const unsigned short* url, int n) {
  return shim_create_secure_browser((void*)(uintptr_t)parent, x, y, w, h, url, n);
}
static int create_shell_hwnd(unsigned long long parent, int x, int y,
                             int w, int h, const unsigned short* url, int n) {
  return shim_create_shell_browser((void*)(uintptr_t)parent, x, y, w, h, url, n);
}
*/
import "C"

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// BrowserContext names the CEF request contexts owned by one Host.
type BrowserContext string

const (
	ContentContext BrowserContext = "content"
	ShellContext   BrowserContext = "shell"
	// SecureContext is the in-memory secure-tab profile: an empty cache path,
	// so CEF keeps it off the record; its readback CachePath is "".
	SecureContext BrowserContext = "secure"
	// PrivateContext is the in-memory profile shared by open private tabs.
	PrivateContext BrowserContext = "private"
)

// ContextReadback describes the actual context returned by CEF for a live
// browser handle. SameExpected and SharesOtherStorage are CEF comparisons,
// not properties inferred from the Go-side handle table.
type ContextReadback struct {
	Handle             Handle
	Context            BrowserContext
	CachePath          string
	SameExpected       bool
	SharesOtherStorage bool
}

// String is the isolation diagnostic shared by creation tickets, browsers
// and Views. Never include CachePath: it can identify the local user.
func (r ContextReadback) String() string {
	return fmt.Sprintf("handle=%d context=%s same_expected=%t shares_other_storage=%t cache_path_empty=%t",
		r.Handle, r.Context, r.SameExpected, r.SharesOtherStorage, r.CachePath == "")
}

// CreateBrowser preserves the existing Browser-tab call sites and profile.
func (h *Host) CreateBrowser(url string, r Rect) (Handle, error) {
	return h.createBrowser(url, r, ContentContext, false)
}

// createControlBrowser creates the hidden chrome://extensions browser, named
// the control browser before CEF's first callback for it.
func (h *Host) createControlBrowser(url string, r Rect) (Handle, error) {
	return h.createBrowser(url, r, ContentContext, true)
}

// CreateSecureBrowser creates a page browser in the secure profile. It is a
// content child in every respect (Chrome style, presentation, close) except
// its profile, and it carries no WebMCP polyfill.
func (h *Host) CreateSecureBrowser(url string, r Rect) (Handle, error) {
	return h.createBrowser(url, r, SecureContext, false)
}

// CreateShellBrowser creates a distinct shell context browser. It does not
// grant an application bridge; that authority belongs to the shell channel.
func (h *Host) CreateShellBrowser(url string, r Rect) (Handle, error) {
	return h.createBrowser(url, r, ShellContext, false)
}

func (h *Host) createBrowser(url string, r Rect, context BrowserContext, control bool) (Handle, error) {
	var out Handle
	// CEF 126's BrowserView overlay path crashes on Windows. Keep the CEF
	// shell Window and put a windowed CEF content browser inside its HWND.
	// Mac embeds a native content NSView beneath the existing shell Views.
	page := context == ContentContext || context == SecureContext
	viewsContent := h.views && page && runtime.GOOS == "darwin"
	dispatch := h.Do
	if page {
		dispatch = h.DoContent
	}
	err := dispatch(func() error {
		u := utf16Units(url)
		var nativeHandle C.int
		if control {
			C.shim_ext_creation_begin()
		}
		if context == SecureContext {
			// Darwin and Linux route this to the same owned content embedding.
			parent := C.ulonglong(h.opts.ParentHWND)
			if h.views {
				parent = C.ulonglong(C.shim_views_window_handle())
			}
			nativeHandle = C.create_secure_hwnd(parent,
				C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H), u16ptr(u), C.int(len(u)))
		} else if viewsContent {
			nativeHandle = C.shim_create_content_view(
				C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H),
				u16ptr(u), C.int(len(u)))
		} else if h.views && context == ContentContext {
			nativeHandle = C.create_content_hwnd(C.ulonglong(C.shim_views_window_handle()),
				C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H), u16ptr(u), C.int(len(u)))
		} else if context == ShellContext {
			nativeHandle = C.create_shell_hwnd(C.ulonglong(h.opts.ParentHWND),
				C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H), u16ptr(u), C.int(len(u)))
		} else {
			nativeHandle = C.create_content_hwnd(C.ulonglong(h.opts.ParentHWND),
				C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H), u16ptr(u), C.int(len(u)))
		}
		runtime.KeepAlive(u)
		if control {
			C.shim_ext_creation_end(nativeHandle)
		}
		if nativeHandle == 0 {
			return fmt.Errorf("cef: create %s browser failed: cause=%s",
				context, C.GoString(C.shim_creation_error()))
		}
		out = Handle(nativeHandle)
		if viewsContent {
			return nil // Native content uses the same readiness/context readback below.
		}
		actual, err := h.contextReadbackOnHost(out)
		if err != nil || actual.Context != context || !actual.SameExpected ||
			actual.SharesOtherStorage || !h.contextPathMatches(actual) {
			C.shim_ext_unbind(nativeHandle)
			C.shim_close(nativeHandle)
			return fmt.Errorf("cef: browser context isolation failed: handle=%d expected=%s actual=%+v read_error=%v",
				out, context, actual, err)
		}
		h.log.Info("cef.browser.context", "module", moduleBrowser, "receipt", true,
			"handle", out, "context", actual.Context,
			"actual_cache_path", actual.CachePath,
			"same_expected", actual.SameExpected,
			"shares_other_storage", actual.SharesOtherStorage)
		return nil
	})
	if err != nil {
		return 0, err
	}
	if viewsContent {
		if err := h.waitViewsBrowser(out, context); err != nil {
			return 0, err
		}
	}
	return out, nil
}

// ReadContext checks the current browser-to-context relationship on CEF's
// owner thread. Invalid or closed handles fail explicitly.
func (h *Host) ReadContext(handle Handle) (ContextReadback, error) {
	var out ContextReadback
	err := h.Do(func() error {
		var err error
		out, err = h.contextReadbackOnHost(handle)
		return err
	})
	return out, err
}

func (h *Host) contextReadbackOnHost(handle Handle) (ContextReadback, error) {
	var native C.shim_context_readback_t
	if C.shim_context_readback(C.int(handle), &native) == 0 {
		return ContextReadback{}, fmt.Errorf("cef: context readback failed for handle=%d", handle)
	}
	var context BrowserContext
	switch native.kind {
	case 1:
		context = ContentContext
	case 2:
		context = ShellContext
	case C.SHIM_CONTEXT_SECURE:
		context = SecureContext
	case C.SHIM_CONTEXT_PRIVATE:
		context = PrivateContext
	default:
		return ContextReadback{}, fmt.Errorf("cef: unknown context kind=%d handle=%d", native.kind, handle)
	}
	return ContextReadback{
		Handle: handle, Context: context,
		CachePath:          decodeUTF16((*C.ushort)(&native.cache_path[0]), C.int(native.cache_len)),
		SameExpected:       native.same_expected != 0,
		SharesOtherStorage: native.shares_other_storage != 0,
	}, nil
}

func (h *Host) contextPathMatches(readback ContextReadback) bool {
	if readback.Context == SecureContext || readback.Context == PrivateContext {
		return readback.CachePath == "" // in memory: CEF reports no cache path
	}
	expected := h.opts.CachePath
	if readback.Context == ShellContext {
		expected = h.opts.ShellCachePath
	}
	return strings.EqualFold(filepath.Clean(readback.CachePath), filepath.Clean(expected))
}
