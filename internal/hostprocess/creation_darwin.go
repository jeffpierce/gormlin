//go:build darwin

package hostprocess

import "strconv"

// CreationToken uses precisely the decimal microsecond start timeval Observe
// compares, through its existing kern.proc.pid observer.
func CreationToken(pid int) (string, bool, error) {
	creation, present, err := processCreation(pid)
	if err != nil || !present {
		return "", present, err
	}
	return strconv.FormatUint(creation, 10), true, nil
}
