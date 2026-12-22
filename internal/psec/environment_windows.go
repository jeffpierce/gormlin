//go:build windows

package psec

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ThreadAttribute is ProcThreadAttributeSecurityEnvironment (35) with the
// INPUT flag. Its value is the environment handle.
const ThreadAttribute = 35 | 0x00020000

// ErrUnsupported means this Windows cannot enforce a per-launch path list.
var ErrUnsupported = errors.New("this Windows version has no process security environments")

const supportDeny = 0x1 // PSE_SUPPORT_FS_DENY

var (
	dll         = windows.NewLazySystemDLL("processmodel.dll")
	procCreate  = dll.NewProc("CreateProcessSecurityEnvironment")
	procClose   = dll.NewProc("CloseProcessSecurityEnvironment")
	procVersion = dll.NewProc("IsProcessSecurityEnvironmentVersionSupported")
	procQuery   = dll.NewProc("QueryProcessSecurityEnvironmentSupport")
)

// Supported reports whether this Windows runs environments with denied paths.
// It asks Windows, never the build number.
var Supported = sync.OnceValue(func() error {
	for _, p := range []*windows.LazyProc{procCreate, procClose, procVersion, procQuery} {
		if err := p.Find(); err != nil {
			return fmt.Errorf("%w: %s is missing", ErrUnsupported, p.Name)
		}
	}
	var available byte
	var minor uint32
	if hr, _, _ := procVersion.Call(Major, uintptr(unsafe.Pointer(&available)), uintptr(unsafe.Pointer(&minor))); int32(hr) < 0 {
		return fmt.Errorf("%w: version query failed: 0x%08X", ErrUnsupported, uint32(hr))
	}
	if available == 0 {
		return fmt.Errorf("%w: schema %d is not available", ErrUnsupported, Major)
	}
	var flags uint64
	if hr, _, _ := procQuery.Call(uintptr(unsafe.Pointer(&flags))); int32(hr) < 0 {
		return fmt.Errorf("%w: support query failed: 0x%08X", ErrUnsupported, uint32(hr))
	}
	if flags&supportDeny == 0 {
		return fmt.Errorf("%w: denied paths are not supported (flags 0x%X)", ErrUnsupported, flags)
	}
	return nil
})

// Create makes an environment. The caller passes its handle to CreateProcess
// through ThreadAttribute and closes it after every process in it has ended.
func Create(s Spec) (windows.Handle, error) {
	if err := Supported(); err != nil {
		return 0, err
	}
	spec := s.encode()
	var h windows.Handle
	hr, _, _ := procCreate.Call(uintptr(unsafe.Pointer(&spec[0])), uintptr(len(spec)), 0, uintptr(unsafe.Pointer(&h)))
	runtime.KeepAlive(spec)
	if int32(hr) < 0 || h == 0 {
		return 0, fmt.Errorf("CreateProcessSecurityEnvironment: 0x%08X", uint32(hr))
	}
	return h, nil
}

// Close ends the environment.
func Close(h windows.Handle) { procClose.Call(uintptr(h)) }
