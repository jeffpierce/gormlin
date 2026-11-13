//go:build !windows && !linux

package oslocation

// Checks is true where Check asks the operating system. On macOS Chromium
// asks for Location Services itself, with the system's own prompt, and
// Gormlin does not read that answer.
const Checks = false

// Check reports that this system was not asked.
func Check() Access { return Access{State: Unknown, Cause: "not_checked_on_this_system"} }
