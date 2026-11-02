package main

import (
	"strings"
	"testing"
)

const chromiumStderr = `[71328:34008:1102/013932.070:ERROR:chrome\browser\extensions\external_registry_loader_win.cc:147] Missing value path for key Software\Google\Chrome\Extensions\x.` + "\n"

// Chromium logs to the same redirected stderr; those lines alone must not
// report a crash on the next boot (seen in every fh49 run's stderr).
func TestChromiumStderrAloneIsNotACrash(t *testing.T) {
	if got := summarizeCrashOutput(crashHeaderPrefix + " pid=1\n" + chromiumStderr); got.crashed {
		t.Fatalf("Chromium log lines were reported as a crash: %+v", got)
	}
}

// A Windows exception trace after Chromium noise is a crash, and its head
// starts at the runtime's own first line.
func TestExceptionTraceAfterChromiumStderrIsACrash(t *testing.T) {
	trace := "Exception 0xc0000005 0x8 0x0 0x7ffd\nPC=0x7ffd\n\nruntime.cgocall(0x1, 0x2)\n\tC:/go/src/runtime/cgocall.go:167\ngoroutine 1 gp=0x1 m=0 mp=0x2 [syscall]:\n"
	got := summarizeCrashOutput(crashHeaderPrefix + " pid=1\n" + chromiumStderr + trace)
	if !got.crashed || got.kind != "signal" || !strings.HasPrefix(got.head, "Exception 0xc0000005") {
		t.Fatalf("exception trace not reported from its first line: %+v", got)
	}
}
