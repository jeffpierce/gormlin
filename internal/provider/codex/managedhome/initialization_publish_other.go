//go:build !windows && !linux && !darwin

package managedhome

func publishInitializedPath(string, string) error {
	return resourceFailure("home_publication_platform_unsupported")
}
