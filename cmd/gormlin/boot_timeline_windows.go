//go:build windows

package main

import (
	"syscall"
	"time"
)

// processCreationTime is when the OS created this process, so the first boot
// timing line can name the time spent before main() ran.
func processCreationTime() (time.Time, bool) {
	var creation, exit, kernel, user syscall.Filetime
	handle, err := syscall.GetCurrentProcess()
	if err != nil {
		return time.Time{}, false
	}
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, creation.Nanoseconds()), true
}
