//go:build !windows && !linux

package sandbox

func (c *linkCheck) otherFilesystems() func(string) bool {
	return func(string) bool { return false }
}

func systemSignInPlaces([]string) []string { return nil }
