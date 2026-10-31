//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"log/slog"
	"runtime"
	"sync"
)

// moduleBrowser is the --debug=browser module name this package logs under
// (CLAUDE.md: `gormlin --debug=browser,bridge`). The w5b join registers
// "browser" in internal/seam/modules.go; the literal here avoids importing
// seam from a leaf package.
const moduleBrowser = "browser"

// EventKind identifies the shape of an Event.
//
// JOIN RECONCILIATION (w5b-join-browser): the numeric values are the landed
// shim.h SHIM_EV_* codes VERBATIM (TITLE=1, CONSOLE=2, ADDRESS=3, CREATED=4,
// BEFORECLOSE=5, LOADEND=6, LOADERROR=7, LOADING_STATE=9). The stand-in header this package
// was first coded against used a different 0-based ordering; the shim's wire
// is the authority, so the decoder now matches it exactly. 0 is never a
// valid kind.
type EventKind int

const (
	EventTitle            EventKind = 1
	EventConsole          EventKind = 2
	EventAddress          EventKind = 3
	EventCreated          EventKind = 4
	EventBeforeClose      EventKind = 5
	EventLoadEnd          EventKind = 6
	EventLoadError        EventKind = 7
	EventLoadStart        EventKind = 8
	EventLoadingState     EventKind = 9
	EventNativeNavigation EventKind = 10
	EventKeyboard         EventKind = 11
	// EventRenderGone is SHIM_EV_RENDERGONE: this browser's renderer process
	// terminated (crash, kill, OOM). The handle stays valid and recovers on a
	// reload/navigate; see crash.go for the typed refusal in between.
	EventRenderGone              EventKind = 12
	EventShellFocusRequested     EventKind = 13
	EventOpenLinkTab             EventKind = 14
	EventDownload                EventKind = 15
	EventContextCopyImage        EventKind = 16
	EventContextSaveImage        EventKind = 17
	EventContextCopyImageAddress EventKind = 18
	EventContextCopyLinkAddress  EventKind = 19
	EventContextClipboardResult  EventKind = 20
)

// Events of a web_fetch windowless browser (fetch_browser.go). They are
// delivered to that session only and never reach Host.Events().
const (
	EventFetchLoadEnd    EventKind = 30
	EventFetchLoadError  EventKind = 31
	EventFetchDownload   EventKind = 32
	EventFetchPopup      EventKind = 33
	EventFetchRenderGone EventKind = 34
	EventFetchClosed     EventKind = 35
)

func (k EventKind) String() string {
	switch k {
	case EventTitle:
		return "title"
	case EventAddress:
		return "address"
	case EventConsole:
		return "console"
	case EventCreated:
		return "created"
	case EventBeforeClose:
		return "before_close"
	case EventLoadEnd:
		return "load_end"
	case EventLoadError:
		return "load_error"
	case EventLoadStart:
		return "load_start"
	case EventLoadingState:
		return "loading_state"
	case EventNativeNavigation:
		return "native_navigation"
	case EventKeyboard:
		return "keyboard"
	case EventRenderGone:
		return "render_gone"
	case EventShellFocusRequested:
		return "shell_focus_requested"
	case EventOpenLinkTab:
		return "open_link_tab"
	case EventDownload:
		return "download"
	case EventFindResult:
		return "find_result"
	case EventContextCopyImage:
		return "context_copy_image"
	case EventContextSaveImage:
		return "context_save_image"
	case EventContextCopyImageAddress:
		return "context_copy_image_address"
	case EventContextCopyLinkAddress:
		return "context_copy_link_address"
	case EventContextClipboardResult:
		return "context_clipboard_result"
	case EventShellContextMenuCommand:
		return "shell_context_menu_command"
	case EventShellContextMenuNotice:
		return "shell_context_menu_notice"
	default:
		return "unknown"
	}
}

// Event is one typed event decoded from the shim's goCefEvent callback.
// Exactly one of the payload fields is populated, per Kind; the others are
// the zero value.
type Event struct {
	Handle           Handle
	Kind             EventKind
	Title            string
	Address          string
	Console          ConsoleMessage
	LoadEnd          LoadEndInfo
	LoadError        LoadErrorInfo
	LoadingState     LoadingStateInfo
	NativeBrowserID  int64
	Native           *NativeNavigationObservation
	Keyboard         KeyboardShortcutInfo
	RenderGone       RenderGoneInfo
	LinkURL          string
	ContextKind      int
	ContextTarget    string
	ContextFrameID   int64
	ClipboardResult  ContextMenuClipboardResult
	ContextMenuIndex int
	ContextMenuCause string
	Download         DownloadInfo
	FetchAux         int // HTTP status, net error code or termination status
	Find             FindInfo
}

// consoleSep matches shim_handlers.c's packing of source+message into
// goCefEvent's single str parameter (see ConsoleMessage's doc comment).
const consoleSep = '|'

// decodeEvent turns the raw goCefEvent parameters into a typed Event. It
// never panics on a malformed console payload -- a missing separator just
// puts the whole string in Message with an empty Source, which is a lossy
// but safe decode rather than a crash on engine input.
func decodeEvent(handle Handle, kind int, str string, aux int64) Event {
	ev := Event{Handle: handle, Kind: EventKind(kind)}
	switch ev.Kind {
	case EventTitle:
		ev.Title = str
	case EventAddress:
		ev.Address = str
	case EventConsole:
		source, message := "", str
		for i, r := range str {
			if r == consoleSep {
				source, message = str[:i], str[i+1:]
				break
			}
		}
		ev.Console = ConsoleMessage{Source: source, Line: aux, Message: message}
	case EventLoadEnd:
		ev.LoadEnd = LoadEndInfo{Status: aux}
	case EventLoadError:
		ev.LoadError = LoadErrorInfo{Code: aux, URL: str}
	case EventLoadStart:
		// No payload.
	case EventLoadingState:
		ev.LoadingState = LoadingStateInfo{
			Loading:      aux&1 != 0,
			CanGoBack:    aux&2 != 0,
			CanGoForward: aux&4 != 0,
		}
	case EventCreated, EventBeforeClose:
		if ev.Kind == EventCreated {
			ev.NativeBrowserID = aux
		}
	case EventFetchLoadEnd, EventFetchLoadError, EventFetchRenderGone:
		ev.FetchAux = int(aux)
	case EventNativeNavigation:
	case EventKeyboard:
		ev.Keyboard = KeyboardShortcutInfo{WindowsKeyCode: aux & 0xffff, Modifiers: (aux >> 16) & 0xffff}
	case EventRenderGone:
		ev.RenderGone = decodeRenderGone(str, aux)
	case EventOpenLinkTab:
		ev.LinkURL = str
	case EventContextCopyImage:
		ev.ContextKind, ev.ContextTarget = int(aux), str
	case EventContextSaveImage:
		ev.ContextKind, ev.ContextTarget = int(aux), str
	case EventContextCopyImageAddress:
		ev.ContextKind, ev.ContextTarget = int(aux), str
	case EventContextCopyLinkAddress:
		ev.ContextKind, ev.ContextTarget = int(aux), str
	}
	return ev
}

// activeHost is the process-wide Host instance goCefEvent and
// goCefSchedulePump dispatch into. The shim's C ABI carries no per-call
// context pointer, only a browser `handle`, so there is no way for a C
// callback to name which Host instance it belongs to. This is fine for
// Gormlin's actual shape: exactly one CEF host runs per process (D1/D4 --
// CEF subprocesses re-exec and exit before this package's Start is ever
// reached). Start stores itself here; Shutdown clears it. Guarded by
// activeHostMu because Start/Shutdown (Go-goroutine callers) race against
// arbitrary CEF-internal threads calling into goCefEvent/goCefSchedulePump
// at any time up to shim_shutdown's return.
var (
	activeHostMu sync.RWMutex
	activeHost   *Host
)

func setActiveHost(h *Host) {
	activeHostMu.Lock()
	activeHost = h
	activeHostMu.Unlock()
}

func clearActiveHost(h *Host) {
	activeHostMu.Lock()
	if activeHost == h {
		activeHost = nil
	}
	activeHostMu.Unlock()
}

func getActiveHost() *Host {
	activeHostMu.RLock()
	defer activeHostMu.RUnlock()
	return activeHost
}

// goCefEvent matches shim_internal.h's extern declaration EXACTLY:
// (int handle, int kind, const unsigned short* str, int len, int aux).
// The stand-in ABI used char*/long long; a mismatched aux width would read
// garbage in the upper 32 bits on the Win64 ABI, so the signature below is
// load-bearing, not cosmetic.
//
//export goCefEvent
func goCefEvent(handle C.int, kind C.int, str *C.ushort, length C.int, aux C.int) {
	h := getActiveHost()
	if h == nil {
		// No host to deliver to (e.g. a straggling callback after
		// Shutdown cleared activeHost). Drop with a log line rather than
		// panicking on the arbitrary C thread this may run on.
		slog.Warn("cef.event.no_active_host", "module", moduleBrowser)
		return
	}
	ev := decodeEvent(Handle(handle), int(kind), decodeUTF16(str, length), int64(aux))
	h.dispatchEvent(ev)
}

// --- browser control: Navigate, Eval, Focus, input --- Grouped here beside
// the event types they exchange with the page. CreateBrowser/SetBounds/Show/
// WindowHandle/Close/Shutdown live in pump.go beside the shim/pump plumbing
// they call through Host.Do.

// Navigate loads url in handle.
func (h *Host) Navigate(handle Handle, url string) error {
	return h.DoHandleMutation(handle, func() error {
		u := utf16Units(url)
		accepted := C.shim_load_url(C.int(handle), u16ptr(u), C.int(len(u)))
		runtime.KeepAlive(u)
		if accepted == 0 {
			return fmt.Errorf("cef: navigation refused: handle=%d main frame unavailable", handle)
		}
		return nil
	})
}

// Eval runs js in handle for measurement/read-only purposes (T3: never
// dispatches input; see shim_input.c's shim_eval_js doc for the same rule on
// the C side). Results, if any, come back over the console event channel.
func (h *Host) Eval(handle Handle, js string) error {
	if err := h.refuseRendererGone(handle, "eval"); err != nil {
		return err
	}
	return h.DoHandleMutation(handle, func() error {
		u := utf16Units(js)
		C.shim_eval_js(C.int(handle), u16ptr(u), C.int(len(u)))
		return nil
	})
}

// Focus gives handle's browser input focus (shim_focus -> set_focus). Typing
// into a page requires the browser to hold focus for key events to route.
func (h *Host) Focus(handle Handle) error {
	if err := h.refuseRendererGone(handle, "focus"); err != nil {
		return err
	}
	return h.DoHandleMutation(handle, func() error {
		C.shim_focus(C.int(handle))
		return nil
	})
}

// Host-injected mouse and keyboard commands live in input_events.go.
