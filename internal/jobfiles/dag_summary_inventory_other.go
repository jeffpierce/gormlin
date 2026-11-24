//go:build !windows && !linux && !darwin

package jobfiles

import "errors"

func dagSummaryHotFiles(string) (map[string][6]uint64, error) {
	return nil, errors.New("durable envelope identity unavailable on this platform")
}
