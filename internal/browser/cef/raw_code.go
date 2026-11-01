package cef

import "strconv"

// rawCode names an engine integer outside a closed enumeration by carrying
// the raw value, e.g. "focus_phase_11", instead of collapsing it to a
// placeholder.
func rawCode(family string, value int) string {
	return family + "_" + strconv.Itoa(value)
}
