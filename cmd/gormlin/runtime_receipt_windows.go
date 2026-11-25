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
	return filetimeSeconds(kernel) + filetimeSeconds(user), true
}

// filetimeSeconds reads a FILETIME that holds a duration (100 ns ticks), as
// GetProcessTimes' kernel and user times do. Filetime.Nanoseconds is for
// dates: it subtracts the 1601-to-1970 offset and, scaled to nanoseconds,
// overflows int64, which made process_cpu_s_since_start about -4.8e9.
func filetimeSeconds(ft syscall.Filetime) float64 {
	ticks := uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
	return float64(ticks) / 1e7
}
