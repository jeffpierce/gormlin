//go:build !windows

package main

import (
	"io"
	"log/slog"
	"os"
)

// Only Windows separates console programs from windowed ones. On macOS and
// Linux a launch's standard streams are used exactly as the process received
// them, so there is no console decision to make or report.

func launchConsoleWriters() (stdout, stderr io.Writer) { return os.Stdout, os.Stderr }

func settleLaunchConsole(osActivation bool) {}

func reportLaunchConsole(logger *slog.Logger) {}
