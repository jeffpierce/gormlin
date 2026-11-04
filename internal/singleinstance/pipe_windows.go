//go:build windows

package singleinstance

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// ackPayload is the primary's acknowledgement. A forwarder that does not read
// it reports ErrForwardRefused rather than claiming the click was delivered.
const ackPayload = "singleinstance:ok"

// pipeListener is the primary's accept loop. One pipe instance is created up
// front and reused across connections, so the name exists for the whole
// primary lifetime and a forwarder never sees a gap where the host looks gone.
type pipeListener struct {
	holder *Holder
	handle windows.Handle
	name   string
}

func newPipeListener(holder *Holder) (*pipeListener, error) {
	name, err := windows.UTF16PtrFromString(holder.names.Pipe)
	if err != nil {
		return nil, err
	}
	// PIPE_REJECT_REMOTE_CLIENTS: this is a local activation route only. A
	// remote process has no business handing this host an event identity.
	handle, err := windows.CreateNamedPipe(name,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_MESSAGE|windows.PIPE_READMODE_MESSAGE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES, maxPayloadBytes, maxPayloadBytes, 0, nil)
	if err != nil {
		return nil, err
	}
	return &pipeListener{holder: holder, handle: handle, name: holder.names.Pipe}, nil
}

// unblock wakes a listener parked in ConnectNamedPipe by connecting to it once
// with the ping payload, which the listener acknowledges and does not deliver.
func (l *pipeListener) unblock() {
	pipe, err := dialPipe(l.name, 500*time.Millisecond)
	if err != nil {
		return
	}
	defer windows.CloseHandle(pipe)
	// The greeting is read and discarded; the ping exists only to wake accept.
	_, _ = readMessage(pipe)
	_ = writeMessage(pipe, pingPayload)
	_, _ = readMessage(pipe)
}

// serveUntilStopped accepts connections until the holder is closed.
func (l *pipeListener) serveUntilStopped() {
	defer windows.CloseHandle(l.handle)
	for {
		select {
		case <-l.holder.stop:
			return
		default:
		}
		err := windows.ConnectNamedPipe(l.handle, nil)
		// ERROR_PIPE_CONNECTED means a client won the race to connect before
		// this call; the connection is live and must still be served.
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			select {
			case <-l.holder.stop:
				return
			default:
			}
			l.holder.logAcceptFailed("pipe", l.name,
				"error_type", "pipe_accept", "error", err.Error())
			// Windows reports a real accept failure per connection attempt, not
			// per listener. Pause briefly so a persistent cause cannot spin.
			time.Sleep(100 * time.Millisecond)
			continue
		}
		l.holder.logAcceptRecovered()
		l.serveConnection()
		_ = windows.FlushFileBuffers(l.handle)
		_ = windows.DisconnectNamedPipe(l.handle)
	}
}

// serveConnection runs one forwarded activation to its acknowledgement.
//
// The greeting carries this process's id first, before the payload is read, so
// the forwarder can grant foreground rights while it still holds them.
func (l *pipeListener) serveConnection() {
	pid := windows.GetCurrentProcessId()
	if err := writeMessage(l.handle, greetingFor(pid)); err != nil {
		l.holder.log.Warn("single instance greeting failed", "effect", "this forwarded launch request was lost; the instance is not brought forward", "module", "singleinstance",
			"root_key", l.holder.names.Key, "error_type", "pipe_write", "error", err.Error())
		return
	}
	payload, err := readMessage(l.handle)
	if err != nil {
		l.holder.log.Warn("single instance read failed", "effect", "this forwarded launch request was lost; the instance is not brought forward", "module", "singleinstance",
			"root_key", l.holder.names.Key, "error_type", "pipe_read", "error", err.Error())
		return
	}
	if payload == pingPayload {
		_ = writeMessage(l.handle, ackPayload)
		return
	}
	delivered := l.holder.deliver(payload)
	l.holder.log.Info("single instance activation received", "module", "singleinstance",
		"receipt", true, "root_key", l.holder.names.Key, "primary_pid", pid,
		"payload_bytes", len(payload), "delivered", delivered)
	if !delivered {
		// The forwarder must not exit reporting success for an activation this
		// host dropped, so the refusal is explicit rather than a bare ack.
		_ = writeMessage(l.handle, "singleinstance:dropped")
		return
	}
	_ = writeMessage(l.handle, ackPayload)
}
