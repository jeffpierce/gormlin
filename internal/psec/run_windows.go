//go:build windows

package psec

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Run starts one short command of ours in env with no console and no output,
// waits for it and returns its exit code. It is stopped after timeout.
func Run(env windows.Handle, token windows.Token, exe, commandLine string, environ []string, timeout time.Duration) (uint32, error) {
	// cmd.exe cannot redirect a stream it does not have.
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer null.Close()
	streams := []windows.Handle{windows.Handle(null.Fd())}
	if err := windows.SetHandleInformation(streams[0], windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return 0, err
	}
	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return 0, err
	}
	defer attributes.Delete()
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&streams[0]), unsafe.Sizeof(streams[0])); err != nil {
		return 0, err
	}
	if err := attributes.Update(ThreadAttribute, unsafe.Pointer(&env), unsafe.Sizeof(env)); err != nil {
		return 0, fmt.Errorf("attach the environment: %w", err)
	}
	var block []uint16
	for _, entry := range environ {
		wide, err := windows.UTF16FromString(entry)
		if err != nil {
			return 0, err
		}
		block = append(block, wide...)
	}
	block = append(block, 0)
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	line, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return 0, err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(system)
	if err != nil {
		return 0, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = streams[0], streams[0], streams[0]
	var pi windows.ProcessInformation
	err = windows.CreateProcessAsUser(token, app, line, nil, nil, true,
		windows.CREATE_NO_WINDOW|windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, &block[0], dir, &si.StartupInfo, &pi)
	runtime.KeepAlive(&env)
	runtime.KeepAlive(streams)
	if err != nil {
		return 0, fmt.Errorf("start %s: %w", exe, err)
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	event, err := windows.WaitForSingleObject(pi.Process, uint32(timeout.Milliseconds()))
	if err != nil {
		return 0, err
	}
	if event != windows.WAIT_OBJECT_0 {
		return 0, errors.Join(fmt.Errorf("no answer within %s", timeout), windows.TerminateProcess(pi.Process, 1))
	}
	var code uint32
	err = windows.GetExitCodeProcess(pi.Process, &code)
	return code, err
}
