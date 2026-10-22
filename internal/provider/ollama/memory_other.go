//go:build !darwin && !windows && !linux

package ollama

import "errors"

func physicalMemoryBytes() (uint64, error) {
	return 0, errors.New("physical_memory_unavailable_for_this_operating_system")
}
