//go:build !windows && !darwin && !linux

package wheel

import "errors"

func Resolve(dx, dy int32) (Resolution, error) {
	return Resolution{}, &Error{Code: "ERR-BROWSER-WHEEL-UNAVAILABLE", Cause: errors.New("platform wheel units are unavailable")}
}
