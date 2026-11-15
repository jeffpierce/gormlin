//go:build windows

package singleinstance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// dialPipe retries only the busy case and shares Forward's absolute deadline.
// ERROR_FILE_NOT_FOUND remains an immediate ErrNoPrimary so only a genuine
// pre-connection absence may reach the caller's become-primary retry.
func dialPipe(name string, deadline time.Time) (windows.Handle, error) {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	for {
		if !time.Now().Before(deadline) {
			return 0, fmt.Errorf("singleinstance: pipe dial deadline expired: %w", context.DeadlineExceeded)
		}
		handle, err := windows.CreateFile(wide,
			windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			if !time.Now().Before(deadline) {
				_ = windows.CloseHandle(handle)
				return 0, fmt.Errorf("singleinstance: pipe dial completed after its deadline: %w", context.DeadlineExceeded)
			}
			return handle, nil
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return 0, ErrNoPrimary
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return 0, fmt.Errorf("singleinstance: open %s: %w", name, err)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, fmt.Errorf("singleinstance: %s stayed busy until the forward deadline: %w", name, context.DeadlineExceeded)
		}
		if remaining > 25*time.Millisecond {
			remaining = 25 * time.Millisecond
		}
		time.Sleep(remaining)
	}
}

// writeMessage sends one terminated UTF-8 message within the existing frame
// limit. Every partial write uses the same exchange deadline.
func writeMessage(pipe windows.Handle, payload, phase string, deadline time.Time, listener *pipeListener, observer pipeIOObserver) error {
	if !utf8.ValidString(payload) {
		return fmt.Errorf("singleinstance: %s is not valid UTF-8", phase)
	}
	raw := []byte(payload + string(messageTerminator))
	if len(raw) > maxPayloadBytes {
		return errors.New("singleinstance: message exceeds the bounded pipe limit")
	}
	for sent := 0; sent < len(raw); {
		rest := raw[sent:]
		written, err := runPipeIO(pipe, listener, phase, deadline, rest, observer,
			func(overlapped *windows.Overlapped, reported *uint32) error {
				return windows.WriteFile(pipe, rest, reported, overlapped)
			})
		if err != nil {
			return err
		}
		if written == 0 {
			return errors.New("singleinstance: pipe accepted no bytes")
		}
		sent += int(written)
	}
	return nil
}

// readMessage reads one complete UTF-8 frame. ERROR_MORE_DATA is a partial
// message indication on message-mode pipes, not a reason to drop its prefix.
func readMessage(pipe windows.Handle, phase string, deadline time.Time, listener *pipeListener, observer pipeIOObserver) (string, error) {
	var out []byte
	chunk := make([]byte, 256)
	for {
		read, err := readPipeBytes(pipe, chunk, deadline, listener, phase, observer)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			return "", err
		}
		if read > 0 {
			out = append(out, chunk[:read]...)
			if len(out) > maxPayloadBytes {
				return "", errors.New("singleinstance: message exceeded the bounded pipe limit before its terminator")
			}
			if index := bytes.IndexByte(out, messageTerminator); index >= 0 {
				if index != len(out)-1 || errors.Is(err, windows.ERROR_MORE_DATA) {
					return "", errors.New("singleinstance: message contains bytes after its terminator")
				}
				if index == 0 {
					return "", errors.New("singleinstance: message is empty")
				}
				if !utf8.Valid(out[:index]) {
					return "", errors.New("singleinstance: message is not valid UTF-8")
				}
				return string(out[:index]), nil
			}
			if len(out) >= maxPayloadBytes {
				return "", errors.New("singleinstance: message exceeded the bounded pipe limit before its terminator")
			}
		}
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			if read == 0 {
				return "", errors.New("singleinstance: pipe reported more message data without making progress")
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if read == 0 {
			return "", errors.New("singleinstance: pipe ended before the message terminator")
		}
	}
}

func readPipeBytes(pipe windows.Handle, buffer []byte, deadline time.Time, listener *pipeListener, phase string, observer pipeIOObserver) (uint32, error) {
	return runPipeIO(pipe, listener, phase, deadline, buffer, observer,
		func(overlapped *windows.Overlapped, reported *uint32) error {
			return windows.ReadFile(pipe, buffer, reported, overlapped)
		})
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
