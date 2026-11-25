//go:build windows

package main

import "syscall"

// processCPUSeconds is the kernel plus user processor time of the whole
// process, every thread included (Go, CEF and cgo).
func processCPUSeconds() (float64, bool) {
	var creation, exit, kernel, user syscall.Filetime
	handle, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, false
	}
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, false
	}
	return float64(kernel.Nanoseconds()+user.Nanoseconds()) / 1e9, true
}
