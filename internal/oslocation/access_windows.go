//go:build windows

package oslocation

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Checks is true where Check asks the operating system.
const Checks = true

// Windows answers through AppCapability("location").CheckAccess
// (Windows.Security.Authorization.AppCapabilityAccess, Windows 10 1903 and
// later), the same question Chromium's Windows location source asks for this
// process before it reads a position.
var (
	combase                    = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoUninitialize         = combase.NewProc("RoUninitialize")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")

	// IAppCapabilityStatics (windows.security.authorization.appcapabilityaccess.h).
	iidAppCapabilityStatics = windows.GUID{Data1: 0x7c353e2a, Data2: 0x46ee, Data3: 0x44e5,
		Data4: [8]byte{0xaf, 0x3d, 0x6a, 0xd3, 0xfc, 0x49, 0xbd, 0x22}}
)

const (
	appCapabilityClass  = "Windows.Security.Authorization.AppCapabilityAccess.AppCapability"
	settingsURI         = "ms-settings:privacy-location"
	roInitMultithreaded = 1
	rpcEChangedMode     = 0x80010106
	// Vtable slots: IUnknown 0-2, IInspectable 3-5, then the interface's own.
	slotRelease     = 2  // IUnknown::Release
	slotCreate      = 8  // IAppCapabilityStatics::Create
	slotCheckAccess = 9  // IAppCapability::CheckAccess
	vtableSlots     = 16 // more than either interface has; only named slots are read
)

// AppCapabilityAccessStatus, in the order Windows numbers it. Chromium treats
// every denial as "off" and a pending prompt as allowed-to-ask; so does this.
var accessStatus = [...]struct {
	state State
	cause string
}{
	{Off, "denied_by_system"},
	{Off, "not_declared_by_app"},
	{Off, "denied_by_user"},
	{Available, "user_prompt_required"},
	{Available, "allowed"},
}

type comObject struct{ vtbl *[vtableSlots]uintptr }

// Check runs on its own locked thread, so the Windows Runtime apartment it
// joins never reaches another goroutine; the thread ends with it.
func Check() Access {
	done := make(chan Access, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread exits with this goroutine
		done <- check()
	}()
	return <-done
}

func failed(stage string, hr uintptr) Access {
	return Access{State: Unknown, Cause: fmt.Sprintf("%s_hresult_0x%08x", stage, uint32(hr))}
}

func check() Access {
	if err := combase.Load(); err != nil {
		return Access{State: Unknown, Cause: "combase_unavailable"}
	}
	hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
	switch uint32(hr) {
	case 0, 1: // S_OK, S_FALSE: this thread joined the apartment; leave it after.
		defer procRoUninitialize.Call()
	case rpcEChangedMode: // already in another apartment, which serves as well.
	default:
		return failed("ro_initialize", hr)
	}
	class, hr := hstring(appCapabilityClass)
	if int32(hr) < 0 {
		return failed("class_name", hr)
	}
	defer procWindowsDeleteString.Call(class)
	var statics *comObject
	hr, _, _ = procRoGetActivationFactory.Call(class,
		uintptr(unsafe.Pointer(&iidAppCapabilityStatics)), uintptr(unsafe.Pointer(&statics)))
	if int32(hr) < 0 || statics == nil {
		return failed("activation_factory", hr)
	}
	defer syscall.SyscallN(statics.vtbl[slotRelease], uintptr(unsafe.Pointer(statics)))
	name, hr := hstring("location")
	if int32(hr) < 0 {
		return failed("capability_name", hr)
	}
	defer procWindowsDeleteString.Call(name)
	var capability *comObject
	hr, _, _ = syscall.SyscallN(statics.vtbl[slotCreate], uintptr(unsafe.Pointer(statics)),
		name, uintptr(unsafe.Pointer(&capability)))
	if int32(hr) < 0 || capability == nil {
		return failed("create_capability", hr)
	}
	defer syscall.SyscallN(capability.vtbl[slotRelease], uintptr(unsafe.Pointer(capability)))
	var status uint32
	hr, _, _ = syscall.SyscallN(capability.vtbl[slotCheckAccess], uintptr(unsafe.Pointer(capability)),
		uintptr(unsafe.Pointer(&status)))
	if int32(hr) < 0 {
		return failed("check_access", hr)
	}
	if int(status) >= len(accessStatus) {
		return Access{State: Unknown, Cause: fmt.Sprintf("access_status_%d", status)}
	}
	got := accessStatus[status]
	return Access{State: got.state, Cause: got.cause, Settings: got.state == Off}
}

// hstring makes a Windows Runtime string; the caller deletes it.
func hstring(s string) (uintptr, uintptr) {
	units, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, 0x80070057 // E_INVALIDARG: the name holds a NUL
	}
	var h uintptr
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&units[0])),
		uintptr(len(units)-1), uintptr(unsafe.Pointer(&h)))
	return h, hr
}

// OpenSettings opens Windows Settings at Privacy & security > Location, where
// location for desktop apps is switched on.
func OpenSettings() error {
	verb, target := windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(settingsURI)
	if err := windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("oslocation: open %s: %w", settingsURI, err)
	}
	return nil
}
