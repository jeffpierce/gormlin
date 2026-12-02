//go:build !windows

package artifactsvc

func writeZoneIdentifier(string) error { return errMotwNotApplicable }
