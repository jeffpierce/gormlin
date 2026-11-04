package singleinstance

import (
	"log/slog"
	"sync"
)

// activationBuffer bounds queued activations. A human clicking toasts cannot
// outrun this; a stuck consumer drops with a logged cause rather than blocking
// the listener, because a blocked listener would also block Close.
const activationBuffer = 16

// Holder is this process's single-instance standing for one data root.
//
// It is constructed by Acquire. A primary owns the OS objects and publishes
// forwarded activations on Activations(). A secondary owns nothing and its
// Activations channel stays empty; the caller forwards with Forward and exits.
type Holder struct {
	names Names
	role  Role
	log   *slog.Logger

	// staleSocketRemoved records that a primary claim on macOS/Linux found
	// and removed its previous owner's activation socket.
	staleSocketRemoved bool

	activations chan string

	closeOnce sync.Once
	closeErr  error
	release   func() error
	stop      chan struct{}
	stopped   sync.WaitGroup
}

// Role reports the observed standing: primary, secondary, or unsupported.
func (h *Holder) Role() Role {
	if h == nil {
		return RoleUnsupported
	}
	return h.role
}

// Primary reports whether this process owns the data root.
func (h *Holder) Primary() bool { return h != nil && h.role == RolePrimary }

// StaleSocketRemoved reports whether this primary claim removed an activation
// socket left by a previous owner of the profile. The claim holds the root
// lock, so that owner exited without releasing it: a crash, a kill, or a force
// quit. Acquire runs before the log file opens; boot reports this afterwards.
func (h *Holder) StaleSocketRemoved() bool { return h != nil && h.staleSocketRemoved }

// Names returns the exact OS object names this holder used.
func (h *Holder) Names() Names {
	if h == nil {
		return Names{}
	}
	return h.names
}

// Activations delivers each activation payload forwarded by a secondary
// process, in arrival order. It is nil-safe and never closed while the holder
// lives, so a consumer select can own it for the whole process lifetime.
func (h *Holder) Activations() <-chan string {
	if h == nil || h.activations == nil {
		// A closed channel keeps a consumer's select honest instead of blocking
		// it forever on a capability this host does not have.
		empty := make(chan string)
		close(empty)
		return empty
	}
	return h.activations
}

// Receipt is the durable log payload for this holder's standing.
func (h *Holder) Receipt() []any {
	if h == nil {
		return []any{"module", "singleinstance", "receipt", true, "role", string(RoleUnsupported)}
	}
	return []any{"module", "singleinstance", "receipt", true, "role", string(h.role),
		"root_key", h.names.Key, "mutex", h.names.Mutex, "pipe", h.names.Pipe}
}

// Close releases the OS objects and stops the listener. It is idempotent and
// safe on a nil or secondary holder.
func (h *Holder) Close() error {
	if h == nil {
		return nil
	}
	h.closeOnce.Do(func() {
		if h.stop != nil {
			close(h.stop)
		}
		if h.release != nil {
			h.closeErr = h.release()
		}
		h.stopped.Wait()
	})
	return h.closeErr
}

// deliver publishes one activation payload. A full buffer is a dropped
// activation with a named cause, never a blocked listener.
func (h *Holder) deliver(payload string) bool {
	if h == nil || h.activations == nil {
		return false
	}
	select {
	case h.activations <- payload:
		return true
	default:
		h.log.Warn("singleinstance activation dropped", "effect", "the second launch's request is dropped and this instance is not brought forward", "module", "singleinstance",
			"root_key", h.names.Key, "error_type", "activation_queue_full",
			"queue_capacity", activationBuffer)
		return false
	}
}
