//go:build !windows

package config

func isProfileSourceBusy(error) bool { return false }
