package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// enrollmentSourceLocator returns the file a file-sourced route reads, chosen
// against the exact admitted revision, after refusing a source another
// account already reads. Non-file routes return "" and are still checked for
// a duplicate environment variable.
func (a *EnrollmentAdmin) enrollmentSourceLocator(ctx context.Context, snapshot config.Snapshot, routeInfo enrollmentRoute, request seam.ProviderRouteEnrollment) (string, error) {
	locator := ""
	if routeInfo.fileSource {
		if routeInfo.native {
			path, _, err := codexSignInLocator(ctx, a.resources.Credentials, snapshot, request.AccountID, a.log)
			if err != nil {
				return "", err
			}
			locator = path
		} else {
			locator = snapshot.Config.ClaudeCredentialsPath
		}
	}
	if err := a.refuseDuplicateSource(ctx, snapshot, request, locator); err != nil {
		return "", err
	}
	return locator, nil
}
