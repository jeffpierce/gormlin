//go:build windows

package singleinstance

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Messages are newline terminated. The pipe is created in message mode, but a
// CreateFile client reads in byte mode unless it renegotiates, so the delimiter
// is what makes a short read detectable on both sides instead of silently
// truncating an event identity.
const messageTerminator = '\n'

const greetingPrefix = "singleinstance:primary_pid="

func greetingFor(pid uint32) string {
	return greetingPrefix + strconv.FormatUint(uint64(pid), 10)
}

// parseGreeting reads the primary's process id. A greeting this process does
// not recognise is reported as absent rather than guessed at.
func parseGreeting(greeting string) (uint32, bool) {
	rest, found := strings.CutPrefix(greeting, greetingPrefix)
	if !found {
		return 0, false
	}
	pid, err := strconv.ParseUint(strings.TrimSpace(rest), 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(pid), true
}

// dialPipe opens the primary's pipe, retrying only the busy case.
//
// ERROR_FILE_NOT_FOUND is the honest "no host owns this root" answer and is
// returned as ErrNoPrimary immediately; retrying it would just delay a launch
// that is entitled to become primary itself.
func dialPipe(name string, timeout time.Duration) (windows.Handle, error) {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		handle, err := windows.CreateFile(wide,
			windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			return handle, nil
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return 0, ErrNoPrimary
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return 0, fmt.Errorf("singleinstance: open %s: %w", name, err)
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("singleinstance: %s stayed busy for %s: %w", name, timeout, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// writeMessage sends one terminated message.
func writeMessage(pipe windows.Handle, payload string) error {
	raw := []byte(payload + string(messageTerminator))
	if len(raw) > maxPayloadBytes {
		return errors.New("singleinstance: message exceeds the bounded pipe limit")
	}
	for sent := 0; sent < len(raw); {
		var written uint32
		if err := windows.WriteFile(pipe, raw[sent:], &written, nil); err != nil {
			return err
		}
		if written == 0 {
			return errors.New("singleinstance: pipe accepted no bytes")
		}
		sent += int(written)
	}
	return nil
}

// readMessage reads one terminated message. A peer that closes mid-message is
// an error, never a partially decoded identity.
func readMessage(pipe windows.Handle) (string, error) {
	var out []byte
	chunk := make([]byte, 256)
	for {
		var read uint32
		err := windows.ReadFile(pipe, chunk, &read, nil)
		if read > 0 {
			out = append(out, chunk[:read]...)
			if index := strings.IndexByte(string(out), messageTerminator); index >= 0 {
				return string(out[:index]), nil
			}
			if len(out) > maxPayloadBytes {
				return "", errors.New("singleinstance: message exceeded the bounded pipe limit before its terminator")
			}
		}
		if err != nil {
			return "", err
		}
		if read == 0 {
			return "", errors.New("singleinstance: pipe ended before the message terminator")
		}
	}
}

var (
	procAllowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")
)

// grantForeground lets the already-running primary raise its own window.
//
// Windows gives the foreground privilege to the process the operator just
// interacted with - this one, launched by the toast click. AllowSetForegroundWindow
// passes that privilege to the primary. The result is logged and never treated
// as the window actually coming up: the visual witness is the primary's own
// window-state readback.
func grantForeground(pid uint32, rootKey string, log *slog.Logger) {
	ret, _, callErr := procAllowSetForegroundWindow.Call(uintptr(pid))
	granted := ret != 0
	attrs := []any{"module", "singleinstance", "root_key", rootKey,
		"primary_pid", pid, "foreground_rights_granted", granted}
	if !granted && callErr != nil {
		attrs = append(attrs, "error_type", "allow_set_foreground", "error", callErr.Error())
	}
	log.Debug("single instance foreground grant", attrs...)
}
