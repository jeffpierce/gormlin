package jobfiles

import (
	"runtime"
	"strings"
)

// callerOutsideJobfiles names the first function on the stack that is not in
// this package ("goals.(*Store).allExcept"). A full build nobody asked for by
// name (a listing that found no index) logs it, so the log says which caller
// paid the cold read.
func callerOutsideJobfiles() string {
	pcs := make([]uintptr, 24)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		name := frame.Function
		if name != "" && !strings.Contains(name, "/internal/jobfiles.") && !strings.HasPrefix(name, "runtime.") {
			if i := strings.LastIndex(name, "/"); i >= 0 {
				name = name[i+1:]
			}
			return name
		}
		if !more {
			return ""
		}
	}
}
