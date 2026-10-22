//go:build !linux

package managedhome

import "strconv"

func validCreationToken(token string) bool {
	if token == "" {
		return false
	}
	v, err := strconv.ParseUint(token, 10, 64)
	return err == nil && v > 0 && strconv.FormatUint(v, 10) == token
}
