package palace

import (
	"errors"
	"os"
)

// readOptionalRegularBytes reads a journal that may not exist yet. A missing file
// is a nil result; anything else that is not a regular file is an error.
func readOptionalRegularBytes(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("palace: journal is not a regular file")
	}
	return os.ReadFile(path)
}
