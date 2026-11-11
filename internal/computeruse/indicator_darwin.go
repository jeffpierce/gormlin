//go:build darwin && cgo

package computeruse

/*
#cgo LDFLAGS: -framework AppKit -framework ApplicationServices -framework CoreFoundation
#include <stdlib.h>
#include "indicator_mac.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"unsafe"
)

type macIndicator struct {
	commandMu sync.Mutex
	mu        sync.Mutex
	visible   bool
	callback  func(string)
	state     State
}

var (
	macIndicatorOnce sync.Once
	macIndicatorOne  *macIndicator
)

func NewIndicator() Indicator {
	macIndicatorOnce.Do(func() { macIndicatorOne = &macIndicator{} })
	return macIndicatorOne
}

func (i *macIndicator) Show(state State, stop func(string)) error {
	i.commandMu.Lock()
	defer i.commandMu.Unlock()
	i.mu.Lock()
	if i.visible {
		i.mu.Unlock()
		return errors.New("computer-use indicator is already visible")
	}
	i.callback, i.state = stop, state
	i.visible = true
	i.mu.Unlock()
	content, detail, accessibility := indicatorText(state)
	cc, cd, ca := C.CString(content), C.CString(detail), C.CString(accessibility)
	defer C.free(unsafe.Pointer(cc))
	defer C.free(unsafe.Pointer(cd))
	defer C.free(unsafe.Pointer(ca))
	var cause *C.char
	if C.CUIndicatorShow(cc, cd, ca, &cause) == 0 {
		i.mu.Lock()
		i.visible, i.callback = false, nil
		i.mu.Unlock()
		return indicatorCause(cause)
	}
	if missing := C.CUIndicatorEscapeMissing(); missing != nil {
		slog.Warn("computer use indicator shown without Escape", "module", "computeruse",
			"effect", "the indicator's Stop button and Stop in Gormlin end the session; the Escape key does not, until Gormlin restarts",
			"cause", C.GoString(missing))
	}
	return nil
}

func (i *macIndicator) Update(state State) error {
	i.commandMu.Lock()
	defer i.commandMu.Unlock()
	i.mu.Lock()
	if !i.visible {
		i.mu.Unlock()
		return errors.New("computer-use indicator is not visible")
	}
	if state.Generation < i.state.Generation || (state.Generation == i.state.Generation && terminalIndicator(i.state.Status) && state.Status == "active") {
		i.mu.Unlock()
		return nil
	}
	i.state = state
	i.mu.Unlock()
	content, detail, accessibility := indicatorText(state)
	cc, cd, ca := C.CString(content), C.CString(detail), C.CString(accessibility)
	defer C.free(unsafe.Pointer(cc))
	defer C.free(unsafe.Pointer(cd))
	defer C.free(unsafe.Pointer(ca))
	var cause *C.char
	if C.CUIndicatorUpdate(cc, cd, ca, &cause) == 0 {
		return indicatorCause(cause)
	}
	return nil
}

func (i *macIndicator) Hide() error {
	i.commandMu.Lock()
	defer i.commandMu.Unlock()
	i.mu.Lock()
	if !i.visible {
		i.mu.Unlock()
		return nil
	}
	i.mu.Unlock()
	var cause *C.char
	ok := C.CUIndicatorHide(&cause) != 0
	if !ok {
		return indicatorCause(cause)
	}
	i.mu.Lock()
	i.visible = false
	i.callback = nil
	i.mu.Unlock()
	return nil
}

//export goMacIndicatorStop
func goMacIndicatorStop(reason *C.char) {
	if macIndicatorOne == nil {
		return
	}
	value := C.GoString(reason)
	macIndicatorOne.mu.Lock()
	callback := macIndicatorOne.callback
	macIndicatorOne.mu.Unlock()
	if callback != nil {
		go callback(value)
	}
}

func indicatorCause(cause *C.char) error {
	if cause == nil {
		return errors.New("native indicator failed without a cause")
	}
	return fmt.Errorf("native computer-use indicator: %s", C.GoString(cause))
}

func indicatorText(state State) (string, string, string) {
	verb := "is using your computer"
	if state.Status == "stopping" || state.Status == "releasing" {
		verb = "is releasing your computer"
	}
	mode := "Accessibility"
	if isMacPointerMode(state.Mode) {
		mode = "Mouse and keyboard"
	}
	target := cleanMacIndicatorText(state.Target, 80)
	if target == "" || strings.EqualFold(target, "Windows desktop") {
		target = "Current desktop"
	}
	content := "Gormlin " + verb
	detail := mode + " · " + target + " · Stop or Escape"
	owner := cleanMacIndicatorText(state.Owner.AgentID, 100)
	if owner == "" {
		owner = "owner unavailable"
	}
	accessible := content + "; owner " + owner + "; " + detail
	if action := cleanMacIndicatorText(state.Action, 100); action != "" {
		accessible += "; action " + action
	}
	return content, detail, accessible
}

func cleanMacIndicatorText(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if len([]rune(value)) > limit {
		value = string([]rune(value)[:limit])
	}
	return value
}

func terminalIndicator(status string) bool {
	return status == "stopping" || status == "stopped" || status == "failed"
}

func isMacPointerMode(mode string) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	return mode == "pointer" || mode == "pointer_control" || mode == "control"
}
