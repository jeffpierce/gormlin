//go:build !windows && !linux && (!darwin || !cgo)

package computeruse

import "runtime"

type unavailableIndicator struct{}

func NewIndicator() Indicator { return unavailableIndicator{} }

func (unavailableIndicator) Show(State, func(string)) error { return unavailableError() }
func (unavailableIndicator) Update(State) error             { return unavailableError() }
func (unavailableIndicator) Hide() error                    { return unavailableError() }

func unavailableError() error {
	return &CapabilityUnavailableError{Capability: "native computer-use indicator", Platform: runtime.GOOS}
}
