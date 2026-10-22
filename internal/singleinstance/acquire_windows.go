//go:build windows

package singleinstance

import (
	"errors"
	"log/slog"
	"time"

	"golang.org/x/sys/windows"
)

// Acquire decides whether this process owns dataRoot.
//
// The decision is a session-local named mutex, which Windows resolves
// atomically across processes: exactly one creator observes a fresh object and
// every later one observes ERROR_ALREADY_EXISTS. The mutex is never waited on
// and never acquired as a lock; only its creation result is the ruling, so a
// primary that dies without releasing anything still frees the name.
//
// A primary also starts the named-pipe listener before returning, so an
// activation forwarded immediately after this call has somewhere to land.
func Acquire(dataRoot string, log *slog.Logger) (*Holder, error) {
	if log == nil {
		log = slog.Default()
	}
	names := NamesFor(dataRoot)
	mutexName, err := windows.UTF16PtrFromString(names.Mutex)
	if err != nil {
		return nil, err
	}
	// initialOwner false: this process never holds the mutex, so no abandoned
	// wait state can outlive it. Creation is the whole ruling.
	handle, err := windows.CreateMutex(nil, false, mutexName)
	switch {
	case errors.Is(err, windows.ERROR_ALREADY_EXISTS):
		// The handle is valid even with this error; release it at once, because
		// a secondary must own nothing.
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		holder := &Holder{names: names, role: RoleSecondary, log: log}
		log.Info("single instance observed", holder.Receipt()...)
		return holder, nil
	case err != nil:
		return nil, err
	}

	holder := &Holder{
		names:       names,
		role:        RolePrimary,
		log:         log,
		activations: make(chan string, activationBuffer),
		stop:        make(chan struct{}),
	}
	listener, err := newPipeListener(holder)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	holder.release = func() error {
		// Unblock the pending accept first: the listener is parked inside
		// ConnectNamedPipe and only a connection wakes it. Then drop the mutex
		// name so the next launch can become primary.
		listener.unblock()
		return windows.CloseHandle(handle)
	}
	holder.stopped.Add(1)
	go func() {
		defer holder.stopped.Done()
		listener.serveUntilStopped()
	}()
	log.Info("single instance claimed", holder.Receipt()...)
	return holder, nil
}

// Forward hands payload to the running primary for dataRoot and waits for its
// acknowledgement.
//
// Before writing the payload it reads the primary's process id from the pipe
// and grants that process foreground rights. This process was started by the
// operator's own click, so it holds the foreground privilege Windows will not
// give the already-running host; without the grant the primary can raise its
// window and still lose the foreground race, and the click would look ignored.
func Forward(dataRoot, payload string, timeout time.Duration, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	if len(payload) == 0 || len(payload) > maxPayloadBytes {
		return errors.New("singleinstance: activation payload is empty or larger than the bounded limit")
	}
	names := NamesFor(dataRoot)
	pipe, err := dialPipe(names.Pipe, timeout)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(pipe)

	greeting, err := readMessage(pipe)
	if err != nil {
		return err
	}
	pid, ok := parseGreeting(greeting)
	if ok {
		grantForeground(pid, names.Key, log)
	}
	if err = writeMessage(pipe, payload); err != nil {
		return err
	}
	ack, err := readMessage(pipe)
	if err != nil {
		return err
	}
	if ack != ackPayload {
		return ErrForwardRefused
	}
	log.Info("single instance forwarded", "module", "singleinstance", "receipt", true,
		"root_key", names.Key, "pipe", names.Pipe, "primary_pid", pid,
		"payload_bytes", len(payload), "acknowledged", true)
	return nil
}
