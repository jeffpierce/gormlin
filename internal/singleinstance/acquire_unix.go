//go:build darwin || linux

package singleinstance

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"syscall"
)

// Acquire claims a data root with an exclusive lock file before startup can
// open its data files or Palace. The primary binds its local activation socket
// before returning; a secondary owns no descriptor and forwards separately.
func acquireUnix(dataRoot string, log *slog.Logger) (*Holder, error) {
	if log == nil {
		log = slog.Default()
	}
	names, _, err := unixNames(dataRoot, true)
	if err != nil {
		return nil, err
	}
	lock, primary, err := lockRoot(names, true)
	if err != nil {
		return nil, fmt.Errorf("singleinstance: claim %s: %w", names.Mutex, err)
	}
	if !primary {
		holder := &Holder{names: names, role: RoleSecondary, log: log}
		log.Info("single instance observed", holder.Receipt()...)
		return holder, nil
	}
	stale, err := removeStaleSocket(names.Pipe)
	if err != nil {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
		return nil, err
	}
	if stale {
		// This logger has no file sink yet; boot repeats it as a WARN through the
		// file-backed logger (Holder.StaleSocketRemoved), so it is INFO here.
		log.Info("single instance stale socket removed", "module", "singleinstance", "receipt", true,
			"pipe", names.Pipe, "cause", "previous_owner_exited_without_release")
	}
	listener, err := net.Listen("unix", names.Pipe)
	if err == nil {
		err = os.Chmod(names.Pipe, 0o600)
	}
	if err != nil {
		if listener != nil {
			_ = listener.Close()
		}
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
		return nil, fmt.Errorf("singleinstance: listen %s: %w", names.Pipe, err)
	}
	state := &macListenerState{listener: listener}
	holder := &Holder{names: names, role: RolePrimary, log: log, staleSocketRemoved: stale,
		activations: make(chan string, activationBuffer), stop: make(chan struct{})}
	holder.release = func() error {
		listenErr := state.close()
		unlockErr := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		closeErr := lock.Close()
		if listenErr != nil {
			return listenErr
		}
		if unlockErr != nil {
			return unlockErr
		}
		return closeErr
	}
	holder.stopped.Add(1)
	go serveMac(holder, state)
	log.Info("single instance claimed", holder.Receipt()...)
	return holder, nil
}
