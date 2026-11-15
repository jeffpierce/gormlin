//go:build windows

package jobprocess

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processPipes struct {
	out, stderr               *os.File
	input, outWrite, errWrite windows.Handle
	readers                   readerClosures
}

func createPipes() (*processPipes, error) {
	p := &processPipes{}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), InheritHandle: 1}
	fail := func(stage string, err error) (*processPipes, error) {
		return nil, errors.Join(failure(stage, err), p.closeChildEnds(), p.closeReaders())
	}
	name, _ := windows.UTF16PtrFromString("NUL")
	var err error
	p.input, err = windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, &sa, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		p.input = 0
		return fail("stdin_null", err)
	}
	makePipe := func(label string) (*os.File, windows.Handle, error) {
		var read, write windows.Handle
		if err := windows.CreatePipe(&read, &write, &sa, 0); err != nil {
			return nil, 0, err
		}
		if err := windows.SetHandleInformation(read, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
			windows.CloseHandle(read)
			windows.CloseHandle(write)
			return nil, 0, err
		}
		return os.NewFile(uintptr(read), label), write, nil
	}
	p.out, p.outWrite, err = makePipe("job-stdout")
	if err != nil {
		return fail("stdout_pipe", err)
	}
	p.stderr, p.errWrite, err = makePipe("job-stderr")
	if err != nil {
		return fail("stderr_pipe", err)
	}
	return p, nil
}

func (p *processPipes) closeChildEnds() error {
	var joined error
	for _, h := range []*windows.Handle{&p.input, &p.outWrite, &p.errWrite} {
		if *h != 0 {
			if err := closeNative("child_stdio_close", *h); err != nil {
				joined = errors.Join(joined, err)
			} else {
				*h = 0
			}
		}
	}
	return joined
}
