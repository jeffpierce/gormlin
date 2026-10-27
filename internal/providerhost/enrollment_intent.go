package providerhost

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxEnrollmentIntentBytes = 2 << 20

// EnrollmentCommandMigration is a transitional empty descriptor. The enrollment
// command table is gone; wave C deletes this function with its callers.
func EnrollmentCommandMigration() ledger.Migration {
	return ledger.Migration{Version: 40, Name: "provider-enrollment-commands"}
}

// readEnrollmentIntent finds nothing: accepted commands are not persisted, so a
// request is always a new command. The activation authority owns replay.
func (a *EnrollmentAdmin) readEnrollmentIntent(_ context.Context, _ seam.ProviderEnrollment, _ seam.SurfaceEndpoint, _ string) (provideractivation.ProviderCommand, bool, error) {
	return provideractivation.ProviderCommand{}, false, nil
}

// saveEnrollmentIntent only bounds the command; it is held by the caller for
// the life of the request and never written anywhere.
func (a *EnrollmentAdmin) saveEnrollmentIntent(_ context.Context, request seam.ProviderEnrollment, _ seam.SurfaceEndpoint, _ string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	raw, err := json.Marshal(command)
	if err != nil || len(raw) > maxEnrollmentIntentBytes {
		a.log.Warn("provider enrollment command refused", "module", "providerhost", "command_id", request.CommandID, "cause", "enrollment_intent_capacity")
		return provideractivation.ProviderCommand{}, enrollmentError(seam.CodeConfigInvalid, "enrollment_intent_capacity")
	}
	return command, nil
}
