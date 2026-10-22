//go:build !windows && !darwin

package main

import "errors"

func providerHostEnvironment() ([]string, error) {
	return nil, errors.New("provider host: native environment is unsupported on this platform")
}
