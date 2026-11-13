//go:build windows

package main

import (
	"io"
	"log"
	"log/slog"
	"os"
	"sync"

	"golang.org/x/sys/windows"
)

// The Windows executable is linked as a windowed (GUI-subsystem) program, so
// Explorer, Start, the taskbar, a notification or a link starts it with its
// window only: no console window, no second taskbar button, and nothing that
// ends Gormlin when it is closed.
//
// A shell starts a windowed program without standard output or error unless it
// redirects them. Command-line use still prints where it was typed: before the
// first write, Gormlin attaches to the console of the process that started it
// and points each stream the parent did not hand over at that console. A stream
// the parent did hand over (a pipe or a file) is kept as it is. A launch the OS
// made to hand over a link, an HTML file or a notification click never
// attaches: the console it would find belongs to whichever program asked the
// OS to open the link, not to a person who typed a Gormlin command.

var procAttachConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")

// attachParentProcess is ATTACH_PARENT_PROCESS: the console of the process
// that started this one.
const attachParentProcess = ^uint32(0)

// Receipt vocabulary for where this launch's standard streams went.
const (
	consoleKeptStreams      = "kept_handed_over_streams"
	consoleOSActivation     = "os_activation_no_console"
	consoleNoParentConsole  = "no_parent_console"
	consoleAttachedParent   = "attached_parent_console"
	consoleStreamHandedOver = "handed_over"
	consoleStreamParent     = "parent_console"
	consoleStreamNone       = "none"
)

type launchConsoleState struct {
	once     sync.Once
	decision string
	stdout   string
	stderr   string
	cause    string
}

var launchConsole launchConsoleState

// launchStream defers the console decision to the first write, so a
// command-line message printed before the launch is classified (a usage error,
// --version) still reaches the terminal.
type launchStream struct{ errorStream bool }

func (s launchStream) Write(p []byte) (int, error) {
	settleLaunchConsole(false)
	if s.errorStream {
		return os.Stderr.Write(p)
	}
	return os.Stdout.Write(p)
}

func launchConsoleWriters() (stdout, stderr io.Writer) {
	return launchStream{}, launchStream{errorStream: true}
}

// settleLaunchConsole decides once where standard output and error go. run
// calls it on the main goroutine right after the flags are parsed, before boot
// starts any other goroutine, so replacing os.Stdout and os.Stderr is not
// observed half-done.
func settleLaunchConsole(osActivation bool) {
	launchConsole.once.Do(func() { launchConsole.settle(osActivation) })
}

func (c *launchConsoleState) settle(osActivation bool) {
	outPresent := stdHandlePresent(windows.STD_OUTPUT_HANDLE)
	errPresent := stdHandlePresent(windows.STD_ERROR_HANDLE)
	c.stdout, c.stderr = handedOverOrNone(outPresent), handedOverOrNone(errPresent)
	switch {
	case outPresent && errPresent:
		c.decision = consoleKeptStreams
		return
	case osActivation:
		c.decision = consoleOSActivation
		return
	}
	if ok, _, err := procAttachConsole.Call(uintptr(attachParentProcess)); ok == 0 {
		// Explorer, Start, the taskbar and every other windowed parent have no
		// console; the streams stay without a destination and the log file
		// holds every record.
		c.decision, c.cause = consoleNoParentConsole, errorText(err)
		return
	}
	c.decision = consoleAttachedParent
	if !outPresent {
		c.stdout = c.useConsoleStream(windows.STD_OUTPUT_HANDLE, &os.Stdout, "/dev/stdout")
	}
	if !errPresent {
		c.stderr = c.useConsoleStream(windows.STD_ERROR_HANDLE, &os.Stderr, "/dev/stderr")
		// The standard logger (and slog before boot installs its own) captured
		// the old stderr when its package started.
		log.SetOutput(os.Stderr)
	}
}

// useConsoleStream opens the attached console's output and makes it this
// process's standard stream, for Go writers and for native code alike.
func (c *launchConsoleState) useConsoleStream(std uint32, target **os.File, name string) string {
	conout, err := windows.UTF16PtrFromString("CONOUT$")
	if err != nil {
		c.cause = err.Error()
		return consoleStreamNone
	}
	handle, err := windows.CreateFile(conout, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		c.cause = err.Error()
		return consoleStreamNone
	}
	if err := windows.SetStdHandle(std, handle); err != nil {
		// Go writers still reach the console through the file below; only
		// native code that asks the OS for the standard handle misses it.
		c.cause = err.Error()
	}
	*target = os.NewFile(uintptr(handle), name)
	return consoleStreamParent
}

// stdHandlePresent reports whether the parent handed this process a usable
// standard handle. A windowed program started from a shell without redirection
// has none.
func stdHandlePresent(std uint32) bool {
	handle, err := windows.GetStdHandle(std)
	if err != nil || handle == 0 || handle == windows.InvalidHandle {
		return false
	}
	_, err = windows.GetFileType(handle)
	return err == nil
}

func handedOverOrNone(present bool) string {
	if present {
		return consoleStreamHandedOver
	}
	return consoleStreamNone
}

// reportLaunchConsole records the console decision once the log exists.
func reportLaunchConsole(logger *slog.Logger) {
	settleLaunchConsole(false)
	c := &launchConsole
	if c.decision == consoleAttachedParent && (c.stdout == consoleStreamNone || c.stderr == consoleStreamNone) {
		logger.Warn("launch console stream unavailable", "module", "cli", "receipt", true, "stage", "launch-console",
			"decision", c.decision, "stdout", c.stdout, "stderr", c.stderr, "cause", c.cause,
			"effect", "command-line output from this launch does not reach the terminal it was started from; the log file has every record")
		return
	}
	logger.Info("boot receipt", "module", "cli", "receipt", true, "stage", "launch-console",
		"decision", c.decision, "stdout", c.stdout, "stderr", c.stderr, "cause", c.cause)
}
