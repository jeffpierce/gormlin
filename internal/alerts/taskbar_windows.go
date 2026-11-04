//go:build windows

package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	badgeSinkName      = "windows_taskbar_overlay"
	clsctxInprocServer = 1
	wmTaskbarBadge     = 0x8000 + 77
	pmNoRemove         = 0x0000
)

var (
	ole32              = windows.NewLazySystemDLL("ole32.dll")
	taskbarUser32      = windows.NewLazySystemDLL("user32.dll")
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	coCreate           = ole32.NewProc("CoCreateInstance")
	getMessage         = taskbarUser32.NewProc("GetMessageW")
	peekMessage        = taskbarUser32.NewProc("PeekMessageW")
	postThreadMessage  = taskbarUser32.NewProc("PostThreadMessageW")
	translateMessage   = taskbarUser32.NewProc("TranslateMessage")
	dispatchMessage    = taskbarUser32.NewProc("DispatchMessageW")
	getCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)
var (
	clsidTaskbarList = windows.GUID{Data1: 0x56FDF344, Data2: 0xFD6D, Data3: 0x11D0, Data4: [...]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3  = windows.GUID{Data1: 0xEA1AFB91, Data2: 0x9E28, Data3: 0x4B86, Data4: [...]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
)

type taskbarBadgeSender struct {
	hwnd         uintptr
	commands     chan taskbarCommand
	stop         chan struct{}
	done         chan struct{}
	ready        chan struct{}
	closeOnce    sync.Once
	mu           sync.Mutex
	closed       bool
	available    atomic.Bool
	threadID     atomic.Uint32
	readiness    <-chan struct{}
	readinessErr func() error
	initErr      error
	log          *slog.Logger
}
type taskbarCommand struct {
	ctx         context.Context
	observation seam.AlertBadgeObservation
	reply       chan error
}

// NewTaskbarBadgeSender creates the native sink and waits for its dedicated
// COM apartment to register ITaskbarList3. No caller thread is used for COM.
func NewTaskbarBadgeSender(hwnd uintptr, readiness <-chan struct{}, readinessErr func() error, log *slog.Logger) TaskbarBadgeSender {
	if log == nil {
		log = slog.Default()
	}
	s := &taskbarBadgeSender{hwnd: hwnd, readiness: readiness, readinessErr: readinessErr, commands: make(chan taskbarCommand, 1), stop: make(chan struct{}), done: make(chan struct{}), ready: make(chan struct{}), log: log}
	if hwnd == 0 {
		s.setInitErr(errors.New("alerts: taskbar badge requires a host window handle"))
		close(s.ready)
		close(s.done)
		return s
	}
	go s.run()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-s.ready:
	case <-timer.C:
		// The host may receive TaskbarButtonCreated after this bounded
		// constructor wait. Keep the STA waiter alive; the delivery poller
		// can retry once Available reports the late initialization.
	}
	return s
}
func (s *taskbarBadgeSender) Available() bool { return s != nil && s.available.Load() }
func (s *taskbarBadgeSender) Set(ctx context.Context, observation seam.AlertBadgeObservation) error {
	if s == nil {
		return errors.New("alerts: taskbar badge sender is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errors.New("alerts: taskbar badge sender is closed")
	}
	if !s.Available() {
		if err := s.getInitErr(); err != nil {
			return err
		}
		return errors.New("alerts: taskbar badge sink unavailable")
	}
	cmd := taskbarCommand{ctx: ctx, observation: observation, reply: make(chan error, 1)}
	select {
	case s.commands <- cmd:
	case <-s.stop:
		return errors.New("alerts: taskbar badge sender is closed")
	case <-ctx.Done():
		return ctx.Err()
	}
	if !s.postWake() {
		return errors.New("alerts: taskbar badge message wake failed")
	}
	select {
	case err := <-cmd.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *taskbarBadgeSender) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.available.Store(false)
		close(s.stop)
		_ = s.postWake()
	})
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
		s.log.Warn("alerts taskbar badge close pending", "module", "alerts", "effect", "shutdown continues; the badge thread finishes in the background", "cleanup_owned", true, "reason", "native COM call has not returned")
	}
}
func (s *taskbarBadgeSender) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.threadID.Store(currentThreadID())
	ensureMessageQueue()
	if s.readinessErr != nil {
		if err := s.readinessErr(); err != nil {
			s.setInitErr(fmt.Errorf("alerts: taskbar host readiness registration failed: %w", err))
			close(s.ready)
			close(s.done)
			return
		}
	}
	if s.readiness == nil {
		s.setInitErr(errors.New("alerts: taskbar host readiness channel is unavailable"))
		close(s.ready)
		close(s.done)
		return
	}
	select {
	case <-s.readiness:
	case <-s.stop:
		close(s.ready)
		close(s.done)
		return
	}
	if s.readinessErr != nil {
		if err := s.readinessErr(); err != nil {
			s.setInitErr(fmt.Errorf("alerts: taskbar host readiness failed: %w", err))
			close(s.ready)
			close(s.done)
			return
		}
	}
	if _, err := interBadgeFont(); err != nil {
		s.setInitErr(err)
		close(s.ready)
		close(s.done)
		return
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		s.setInitErr(fmt.Errorf("alerts: taskbar COM initialization failed: %w", err))
		close(s.ready)
		close(s.done)
		return
	}
	defer windows.CoUninitialize()
	if s.stopping() {
		close(s.ready)
		close(s.done)
		return
	}
	taskbar, err := newTaskbarList()
	if err != nil {
		s.setInitErr(err)
		close(s.ready)
		close(s.done)
		return
	}
	if s.stopping() {
		taskbar.release()
		close(s.ready)
		close(s.done)
		return
	}
	s.available.Store(true)
	close(s.ready)
	defer func() {
		_ = taskbar.overlay(s.hwnd, 0, nil)
		taskbar.release()
		s.rejectPending()
		s.available.Store(false)
		close(s.done)
	}()
	for {
		var message taskbarMessage
		result, _, callErr := getMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			if int32(result) < 0 {
				s.setInitErr(fmt.Errorf("alerts: taskbar message pump failed: %w", callErr))
			}
			return
		}
		if message.message == wmTaskbarBadge {
			s.drain(taskbar)
			if s.stopping() {
				return
			}
		} else {
			translateMessage.Call(uintptr(unsafe.Pointer(&message)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
		}
	}
}

func badgeIcon(observation seam.AlertBadgeObservation) (uintptr, *uint16, error) {
	if observation.Observed && !observation.CeilingStopped && observation.WaitingCount == 0 {
		return 0, nil, nil
	}
	label, description, background, foreground := "?", "Gormlin badge status not observed", amberBackground, amberForeground
	if observation.Observed {
		if observation.CeilingStopped {
			label, description, background, foreground = "!", "Gormlin request ceiling stopped dispatch", redBackground, redForeground
		} else if observation.WaitingCount < 0 {
			return 0, nil, errors.New("alerts: taskbar badge waiting count is negative")
		} else {
			label = strconv.FormatInt(observation.WaitingCount, 10)
			description = "Gormlin operator holds waiting: " + label
		}
	}
	icon, err := makeIcon(label, background, foreground)
	if err != nil {
		return 0, nil, err
	}
	desc, err := windows.UTF16PtrFromString(description)
	if err != nil {
		destroy(icon)
		return 0, nil, err
	}
	return icon, desc, nil
}

var _ TaskbarBadgeSender = (*taskbarBadgeSender)(nil)

func (s *taskbarBadgeSender) setInitErr(err error) {
	s.mu.Lock()
	if s.initErr == nil {
		s.initErr = err
	}
	s.mu.Unlock()
}

func (s *taskbarBadgeSender) getInitErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.initErr
}
