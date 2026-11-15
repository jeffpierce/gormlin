//go:build !windows && !darwin && !linux

package palace

import "errors"

var errSimilarityTempBusy = errors.New("similarity temp lock is busy")

type similarityTempLock struct{}

func similarityTempAcquire(string, bool) (*similarityTempLock, error) {
	return nil, errors.New("similarity temp: OS locking unsupported on this platform")
}
func (*similarityTempLock) Close() error { return nil }
