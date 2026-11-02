package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// crashStderrKeep holds the file so its handle stays open for the process.
var crashStderrKeep *os.File

// redirectRuntimeStderr points the process stderr handle at the crash file.
// Go prints a Windows exception trace (winthrow) with m.dying unset, so
// debug.SetCrashOutput never sees it; the runtime writes it to GetStdHandle(2).
func redirectRuntimeStderr(file *os.File) (bool, error) {
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd())); err != nil {
		return false, err
	}
	crashStderrKeep = file
	return true, nil
}
