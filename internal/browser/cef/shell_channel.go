//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxShellWireUnits = 64 << 20
const maxShellInboundBytes = seam.PalaceMemoryMaxJSONBytes + 1024

// ErrShellNotReady means the bound shell has no validated main-frame renderer
// generation yet. Startup state may be replayed after activation; replies and
// commands must retain the refusal so callers do not mistake them for effects.
var ErrShellNotReady = errors.New("cef: shell renderer not ready")

type shellChannelBinding struct {
	host       *Host
	handle     Handle
	cb         func(string)
	activation *shellActivationObserver
	queue      chan string
	diag       chan int
	stop       chan struct{}
	once       sync.Once
}

var shellBindingState struct {
	sync.Mutex
	current *shellChannelBinding
}

// BindShellChannel connects an exact shell-context handle to the existing
// frontend transport. Bind while the browser is at about:blank, then navigate
// to ShellURL so the native V8 channel exists before compiled app JavaScript.
// Reloads retain the binding; every message checks current frame
// and renderer generation. Close/host shutdown retires it.
func (h *Host) BindShellChannel(handle Handle,
	onMessage func(string)) error {
	if h == nil || onMessage == nil {
		return fmt.Errorf("cef: shell channel requires host and callback")
	}
	readback, err := h.ReadContext(handle)
	if err != nil || readback.Context != ShellContext {
		return fmt.Errorf("cef: shell channel requires shell handle: handle=%d readback=%+v error=%v",
			handle, readback, err)
	}
	binding := &shellChannelBinding{host: h, handle: handle, cb: onMessage,
		queue: make(chan string, 64), diag: make(chan int, 64), stop: make(chan struct{})}
	shellBindingState.Lock()
	if shellBindingState.current != nil {
		shellBindingState.Unlock()
		return fmt.Errorf("cef: shell channel is already bound")
	}
	shellBindingState.current = binding
	shellBindingState.Unlock()
	if err := h.Do(func() error {
		if rc := C.shim_shell_bind(C.int(handle)); rc != 0 {
			return fmt.Errorf("cef: native shell bind refused: handle=%d code=%d", handle, rc)
		}
		return nil
	}); err != nil {
		retireShellBinding(binding)
		return err
	}
	go binding.deliver()
	go binding.diagnostics()
	return nil
}

// PostShellMessage sends the exact JSON transport string to the current shell
// main frame. Native code checks binding, context, a gormlin://shell/ frame URL
// and generation again at send time; this refuses a stale or navigated-away
// shell.
func (h *Host) PostShellMessage(handle Handle, message string) error {
	return h.PostShellMessageIn(handle, message, "")
}

// PostShellMessageIn posts like PostShellMessage; module names the debug module
// the dispatch lines of this message log under ("" keeps browser).
func (h *Host) PostShellMessageIn(handle Handle, message string, module string) error {
	if h == nil || !utf8.ValidString(message) || len(message) > 128<<20 {
		return fmt.Errorf("cef: invalid or oversized shell message")
	}
	shellBindingState.Lock()
	binding := shellBindingState.current
	bound := binding != nil && binding.host == h && binding.handle == handle
	shellBindingState.Unlock()
	if !bound {
		return fmt.Errorf("cef: shell channel is not bound: handle=%d", handle)
	}
	units := utf16Units(message)
	if len(units) > maxShellWireUnits {
		return fmt.Errorf("cef: shell message exceeds shared-memory wire limit: units=%d", len(units))
	}
	err := h.DoContext(withDispatchModule(context.Background(), module), func() error {
		rc := C.shim_shell_post(C.int(handle), u16ptr(units), C.int(len(units)))
		if rc != 0 {
			if rc == 2 {
				return fmt.Errorf("cef: shell post refused: handle=%d code=%d: %w", handle, rc, ErrShellNotReady)
			}
			return fmt.Errorf("cef: shell post refused: handle=%d code=%d", handle, rc)
		}
		return nil
	})
	runtime.KeepAlive(units)
	return err
}

func retireShellBinding(binding *shellChannelBinding) {
	shellBindingState.Lock()
	if shellBindingState.current == binding {
		shellBindingState.current = nil
	}
	observer := binding.activation
	binding.activation = nil
	if observer != nil {
		close(observer.wake)
	}
	shellBindingState.Unlock()
	binding.once.Do(func() { close(binding.stop) })
}
func retireHostShellBinding(host *Host) {
	shellBindingState.Lock()
	binding := shellBindingState.current
	shellBindingState.Unlock()
	if binding != nil && binding.host == host {
		retireShellBinding(binding)
	}
}
func (b *shellChannelBinding) deliver() {
	for {
		select {
		case message := <-b.queue:
			select {
			case <-b.stop:
				return
			default:
			}
			b.cb(message)
		case <-b.stop:
			return
		case <-b.host.doneCh:
			return
		}
	}
}
func (b *shellChannelBinding) diagnostics() {
	for {
		select {
		case reason := <-b.diag:
			if reason == 0 {
				b.host.log.Info("cef.shell.channel_activated", "module", moduleBrowser,
					"handle", b.handle, "receipt", true)
			} else {
				b.host.log.Warn("cef.shell.channel_rejected", "module", moduleBrowser,
					"handle", b.handle, "reason", shellRejection(reason))
			}
		case <-b.stop:
			return
		case <-b.host.doneCh:
			return
		}
	}
}
func shellRejection(reason int) string {
	switch reason {
	case 1:
		return "not_live_shell_main_frame"
	case 2:
		return "malformed_activation"
	case 3:
		return "stale_renderer_generation"
	case 4:
		return "malformed_shared_wire"
	case 5:
		return "message_exceeds_bridge_limit"
	case 6:
		return "inbound_queue_full"
	default:
		return rawCode("shell_rejection", reason)
	}
}

//export goCefShellActivated
func goCefShellActivated(handle C.int) {
	offerShellActivation(Handle(handle))
}

//export goCefShellInbound
func goCefShellInbound(handle C.int, body *C.ushort, length C.int) {
	if body == nil || length < 0 || length > maxShellWireUnits {
		return
	}
	message := decodeUTF16(body, length)
	if len(message) > maxShellInboundBytes {
		goCefShellRejected(handle, 5)
		return
	}
	shellBindingState.Lock()
	binding := shellBindingState.current
	if binding == nil || binding.handle != Handle(handle) {
		shellBindingState.Unlock()
		return
	}
	select {
	case binding.queue <- message:
	default:
		select {
		case binding.diag <- 6:
		default:
		}
	}
	shellBindingState.Unlock()
}

//export goCefShellRejected
func goCefShellRejected(handle C.int, reason C.int) {
	shellBindingState.Lock()
	binding := shellBindingState.current
	if binding != nil && binding.handle == Handle(handle) {
		select {
		case binding.diag <- int(reason):
		default:
		}
	}
	shellBindingState.Unlock()
}

//export goCefShellRetired
func goCefShellRetired(handle C.int, reason C.int) {
	shellBindingState.Lock()
	binding := shellBindingState.current
	shellBindingState.Unlock()
	if binding != nil && binding.handle == Handle(handle) {
		retireShellBinding(binding)
		go binding.host.log.Info("cef.shell.channel_retired", "module", moduleBrowser,
			"handle", binding.handle, "reason", int(reason))
	}
}
