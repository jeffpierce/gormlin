//go:build !windows && !unix

package managedhome

import "context"

const v2OwnerContract = "unsupported-process-owner"

func leasePGID(leaseMarker) int { return 0 }

func currentSessionID(ctx context.Context) (uint32, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return 0, unsupportedManagedHome
}
func probeNamedJob(string) (jobState, error)                { return jobUnsupported, unsupportedManagedHome }
func probeLeaseJob(leaseMarker) (jobState, error)           { return jobUnsupported, unsupportedManagedHome }
func terminateOrphanJob(context.Context, leaseMarker) error { return unsupportedManagedHome }
