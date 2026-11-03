package main

import (
	"fmt"
	"io"
)

// earlyVersion answers --version before the CEF gate, NSApp, or any monitor
// exists. It runs first in main so the flag prints the version and exits on
// every OS with no application or engine initialization. The full flag
// parser still handles --version (run) for in-process callers.
func earlyVersion(args []string, stdout io.Writer) bool {
	for _, a := range args {
		switch a {
		case "--version", "-version", "--version=true", "-version=true":
			fmt.Fprintf(stdout, "gormlin version %s\n", version)
			return true
		}
	}
	return false
}
