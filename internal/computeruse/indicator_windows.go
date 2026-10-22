//go:build windows

package computeruse

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

const (
	indicatorCommandMessage = 0x8000 + 41
	indicatorClassName      = "GormlinComputerUseIndicatorV1"
)

type nativeIndicator struct {
	mu              sync.Mutex
	commandMu       sync.Mutex
	threadID        uint32
	commands        chan indicatorCommand
	threadDone      chan struct{}
	ready           chan error
	callback        func(string)
	stopped         bool
	hwnd            uintptr
	text            uintptr
	detail          uintptr
	button          uintptr
	font            uintptr
	detailFont      uintptr
	backgroundBrush uintptr
	palette         indicatorPalette
	hook            uintptr
	closing         bool
	state           State
	dpi             uint32
	stopMu          sync.Mutex
}

type indicatorCommand struct {
	state State
	hide  bool
	done  chan error
}

var (
	indicatorInstanceMu sync.Mutex
	indicatorInstance   *nativeIndicator
)

// NewIndicator returns the process-wide native indicator. One desktop can own
// only one computer-use session, so exposing multiple independent indicators
// would create a misleading second Stop surface.
func NewIndicator() Indicator {
	indicatorInstanceMu.Lock()
	defer indicatorInstanceMu.Unlock()
	if indicatorInstance == nil {
		indicatorInstance = &nativeIndicator{}
	}
	return indicatorInstance
}

func (i *nativeIndicator) Show(state State, stop func(string)) error {
	i.mu.Lock()
	if i.threadID != 0 {
		i.mu.Unlock()
		return errors.New("computer-use indicator is already visible")
	}
	i.callback = stop
	i.commands = make(chan indicatorCommand, 8)
	i.threadDone = make(chan struct{})
	i.ready = make(chan error, 1)
	i.mu.Unlock()
	i.stopMu.Lock()
	i.stopped = false
	i.stopMu.Unlock()
	go i.run(state)
	return <-i.ready
}

func (i *nativeIndicator) Update(state State) error {
	i.commandMu.Lock()
	defer i.commandMu.Unlock()
	i.mu.Lock()
	commands, threadID, threadDone := i.commands, i.threadID, i.threadDone
	i.mu.Unlock()
	if commands == nil || threadID == 0 {
		return errors.New("computer-use indicator is not visible")
	}
	return i.send(indicatorCommand{state: state}, commands, threadID, threadDone)
}

func (i *nativeIndicator) Hide() error {
	i.commandMu.Lock()
	defer i.commandMu.Unlock()
	i.mu.Lock()
	commands, threadID, threadDone := i.commands, i.threadID, i.threadDone
	i.mu.Unlock()
	if commands == nil || threadID == 0 {
		return nil
	}
	return i.send(indicatorCommand{hide: true}, commands, threadID, threadDone)
}

func (i *nativeIndicator) send(command indicatorCommand, commands chan indicatorCommand, threadID uint32, threadDone <-chan struct{}) error {
	command.done = make(chan error, 1)
	select {
	case commands <- command:
	case <-threadDone:
		return errors.New("computer-use indicator message thread stopped")
	}
	if !postThreadMessage(threadID, indicatorCommandMessage, 0, 0) {
		i.requestStop("indicator_unavailable")
		return fmt.Errorf("post indicator command: %w", syscall.GetLastError())
	}
	select {
	case err := <-command.done:
		return err
	case <-threadDone:
		select {
		case err := <-command.done:
			return err
		default:
			return errors.New("computer-use indicator message thread stopped before applying state")
		}
	}
}

func (i *nativeIndicator) run(initial State) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer func() {
		i.mu.Lock()
		i.threadID, i.commands = 0, nil
		done := i.threadDone
		i.mu.Unlock()
		close(done)
	}()
	i.mu.Lock()
	i.threadID = currentThreadID()
	i.state = initial
	i.closing = false
	i.mu.Unlock()
	if err := i.createWindow(); err != nil {
		i.ready <- err
		return
	}
	if !i.installEscapeHook() {
		i.destroyWindow()
		i.ready <- fmt.Errorf("install Escape stop hook: %w", syscall.GetLastError())
		return
	}
	if _, err := i.applyState(initial); err != nil {
		i.removeEscapeHook()
		i.destroyWindow()
		i.ready <- err
		return
	}
	procShowWindow.Call(i.hwnd, swShowNoActivate)
	if !i.raiseTopmost() {
		i.removeEscapeHook()
		i.destroyWindow()
		i.ready <- fmt.Errorf("show indicator: %w", syscall.GetLastError())
		return
	}
	procUpdateWindow.Call(i.hwnd)
	procUpdateWindow.Call(i.text)
	messageBeep(0x40)
	i.ready <- nil
	hidden := i.messageLoop()
	i.removeEscapeHook()
	i.destroyWindow()
	if hidden == nil {
		i.requestStop("indicator_unavailable")
	}
	if hidden != nil {
		hidden.done <- nil
	}
}

func (i *nativeIndicator) messageLoop() *indicatorCommand {
	var msg nativeMessage
	for {
		result, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) <= 0 {
			return nil
		}
		if msg.Message == indicatorCommandMessage {
			select {
			case command := <-i.commands:
				if command.hide {
					return &command
				}
				previousMode := i.state.Mode
				applied, err := i.applyState(command.state)
				if err != nil {
					i.requestStop("indicator_unavailable")
					command.done <- err
					continue
				}
				if !applied {
					command.done <- nil
					continue
				}
				if isPointerTransition(previousMode, command.state.Mode) {
					messageBeep(0x40)
				}
				command.done <- nil
			default:
			}
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (i *nativeIndicator) requestStop(reason string) {
	i.stopMu.Lock()
	if i.stopped {
		i.stopMu.Unlock()
		return
	}
	i.stopped = true
	i.mu.Lock()
	callback := i.callback
	i.mu.Unlock()
	i.stopMu.Unlock()
	if callback != nil {
		go callback(reason)
	}
}

func isPointerTransition(previous, next string) bool {
	return !isPointerMode(previous) && isPointerMode(next)
}
