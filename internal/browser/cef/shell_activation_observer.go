//go:build windows || darwin || linux

package cef

import "fmt"

type shellActivationObserver struct {
	fn      func()
	pending uint64 // guarded by shellBindingState
	wake    chan struct{}
}

// ObserveShellActivation reports each validated renderer-channel activation,
// including after reload. Attach before navigating to ShellURL. The callback
// runs outside the CEF thread and must return promptly. Cancel stops future
// deliveries; an already running callback may finish.
func (h *Host) ObserveShellActivation(handle Handle, fn func()) (func(), error) {
	if h == nil || fn == nil {
		return nil, fmt.Errorf("cef: shell activation observer requires a host and callback")
	}
	shellBindingState.Lock()
	b := shellBindingState.current
	if b == nil || b.host != h || b.handle != handle || b.activation != nil {
		shellBindingState.Unlock()
		return nil, fmt.Errorf("cef: activation observer requires bound shell handle=%d", handle)
	}
	o := &shellActivationObserver{fn: fn, wake: make(chan struct{}, 1)}
	b.activation = o
	shellBindingState.Unlock()
	cancel := func() {
		shellBindingState.Lock()
		if b.activation == o {
			b.activation = nil
			close(o.wake)
		}
		shellBindingState.Unlock()
	}
	finish, admitted := h.life.shellObservers.retain(cancel)
	if !admitted {
		cancel()
		return nil, fmt.Errorf("cef: shell observers are retired")
	}
	go func() {
		defer finish()
		defer cancel()
		for range o.wake {
			for {
				shellBindingState.Lock()
				if b.activation != o || o.pending == 0 {
					shellBindingState.Unlock()
					break
				}
				o.pending--
				shellBindingState.Unlock()
				func() {
					defer func() {
						if recover() != nil {
							h.log.Error("cef.shell.activation_observer_panic", "module", moduleBrowser, "cause", "observer_callback_panicked", "effect", "activation_not_delivered_to_shell", "handle", handle)
						}
					}()
					o.fn()
				}()
			}
		}
	}()
	return cancel, nil
}

func offerShellActivation(handle Handle) {
	shellBindingState.Lock()
	b := shellBindingState.current
	if b != nil && b.handle == handle {
		select {
		case b.diag <- 0:
		default:
		}
		if o := b.activation; o != nil {
			o.pending++
			select {
			case o.wake <- struct{}{}:
			default:
			}
		}
	}
	shellBindingState.Unlock()
}
