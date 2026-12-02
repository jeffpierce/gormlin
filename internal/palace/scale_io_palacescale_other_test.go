//go:build palacescale && !windows

package palace_test

// scaleIO is unmeasured off Windows; the result says so per sample.
type scaleIO struct{ read, written uint64 }

func scaleProcessIO() (scaleIO, bool) { return scaleIO{}, false }

func scaleLowerPriority() string { return "unchanged: not windows" }

func scalePeakWorkingSet() uint64 { return 0 }
