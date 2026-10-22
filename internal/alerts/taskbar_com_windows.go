//go:build windows

package alerts

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

type taskbarList3 struct{ vtbl *taskbarVtbl }
type taskbarVtbl struct {
	QueryInterface, AddRef, Release, HrInit                                                   uintptr
	AddTab, DeleteTab, ActivateTab, SetActiveAlt, MarkFullscreenWindow                        uintptr
	SetProgressValue, SetProgressState, RegisterTab, UnregisterTab, SetTabOrder, SetTabActive uintptr
	ThumbBarAddButtons, ThumbBarUpdateButtons, ThumbBarSetImageList, SetOverlayIcon           uintptr
}

func newTaskbarList() (*taskbarList3, error) {
	var object unsafe.Pointer
	hr, _, _ := coCreate.Call(uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(&iidTaskbarList3)), uintptr(unsafe.Pointer(&object)))
	runtime.KeepAlive(&clsidTaskbarList)
	runtime.KeepAlive(&iidTaskbarList3)
	if failed(hr) || object == nil {
		return nil, fmt.Errorf("alerts: CoCreateInstance taskbar failed: HRESULT(0x%08X)", uint32(hr))
	}
	t := (*taskbarList3)(object)
	if err := t.hrInit(); err != nil {
		t.release()
		return nil, err
	}
	return t, nil
}

func (t *taskbarList3) hrInit() error {
	hr, _, _ := syscall.Syscall(t.vtbl.HrInit, 1, uintptr(unsafe.Pointer(t)), 0, 0)
	if failed(hr) {
		return fmt.Errorf("alerts: ITaskbarList3::HrInit failed: HRESULT(0x%08X)", uint32(hr))
	}
	return nil
}

func (t *taskbarList3) overlay(hwnd, icon uintptr, description *uint16) error {
	hr, _, _ := syscall.Syscall6(t.vtbl.SetOverlayIcon, 4, uintptr(unsafe.Pointer(t)), hwnd, icon, uintptr(unsafe.Pointer(description)), 0, 0)
	if failed(hr) {
		return fmt.Errorf("alerts: ITaskbarList3::SetOverlayIcon failed: HRESULT(0x%08X)", uint32(hr))
	}
	return nil
}

func (t *taskbarList3) release() {
	_, _, _ = syscall.Syscall(t.vtbl.Release, 1, uintptr(unsafe.Pointer(t)), 0, 0)
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }
func destroy(icon uintptr)   { _, _, _ = destroyIcon.Call(icon) }

func (s *taskbarBadgeSender) rejectPending() {
	for {
		select {
		case cmd := <-s.commands:
			cmd.reply <- errors.New("alerts: taskbar badge sender is closed")
		default:
			return
		}
	}
}
func (s *taskbarBadgeSender) drain(taskbar *taskbarList3) {
	for {
		select {
		case cmd := <-s.commands:
			if s.stopping() {
				cmd.reply <- errors.New("alerts: taskbar badge sender is closed")
				continue
			}
			cmd.reply <- s.apply(taskbar, cmd)
		default:
			return
		}
	}
}
func (s *taskbarBadgeSender) apply(taskbar *taskbarList3, cmd taskbarCommand) error {
	if err := cmd.ctx.Err(); err != nil {
		return err
	}
	icon, description, err := badgeIcon(cmd.observation)
	if err != nil {
		return err
	}
	if icon != 0 {
		defer destroy(icon)
	}
	return taskbar.overlay(s.hwnd, icon, description)
}
func (s *taskbarBadgeSender) postWake() bool {
	threadID := s.threadID.Load()
	if threadID == 0 {
		return false
	}
	result, _, _ := postThreadMessage.Call(uintptr(threadID), wmTaskbarBadge, 0, 0)
	return result != 0
}
func (s *taskbarBadgeSender) stopping() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}
func currentThreadID() uint32 {
	result, _, _ := getCurrentThreadID.Call()
	return uint32(result)
}
func ensureMessageQueue() {
	var message taskbarMessage
	_, _, _ = peekMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, pmNoRemove)
}

type taskbarMessage struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	point          struct{ x, y int32 }
}
