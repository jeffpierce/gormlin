//go:build windows

package main

import (
	"syscall"
	"testing"
)

// GetProcessTimes' kernel and user times are durations in 100 ns ticks; read as dates (Filetime.Nanoseconds)
// they gave -4842203119 s on the 0.1.645 boot.
func TestFiletimeSecondsReadsADuration(t *testing.T) {
	twoHours := uint64(7200 * 10_000_000) // ticks; more than 32 bits
	cases := []struct {
		ft   syscall.Filetime
		want float64
	}{
		{syscall.Filetime{}, 0},
		{syscall.Filetime{LowDateTime: 10_000_000}, 1},
		{syscall.Filetime{HighDateTime: uint32(twoHours >> 32), LowDateTime: uint32(twoHours)}, 7200},
	}
	for _, c := range cases {
		if got := filetimeSeconds(c.ft); got != c.want {
			t.Fatalf("filetimeSeconds(%+v) = %v, want %v", c.ft, got, c.want)
		}
	}
}
