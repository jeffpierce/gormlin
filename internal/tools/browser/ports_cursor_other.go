//go:build !windows && !darwin

package browser

import "errors"

func getCursorPos() (x, y int, err error) {
	return 0, 0, errors.New("physical cursor measurement unavailable")
}
