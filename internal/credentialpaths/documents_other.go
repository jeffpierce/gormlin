//go:build !windows

package credentialpaths

var documentsFolder = func() string { return "" }
