//go:build darwin

package diaghost

import "golang.org/x/sys/unix"

func platformVersion() string {
	value, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return ""
	}
	return value
}
