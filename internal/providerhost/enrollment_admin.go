package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// EnrollmentAdmin owns the narrow provider-enrollment admission boundary. It
// retains only trusted authorities and never stores resolved credential handles.
type EnrollmentAdmin struct {
	db           *homes.Homes
	config       *config.Authority
	resources    *Resources
	log          *slog.Logger
	gate         chan struct{}
	operationsMu sync.Mutex
	operations   map[seam.OpaqueID]map[*connectionOperation]struct{}
}

func NewEnrollmentAdmin(db *homes.Homes, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderEnrollmentAdmin {
	if log == nil {
		log = slog.Default()
	}
	return &EnrollmentAdmin{db: db, config: authority, resources: resources, log: log, gate: make(chan struct{}, 1)}
}

func NewProviderRouteEnrollmentAdmin(db *homes.Homes, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderRouteEnrollmentAdmin {
	return NewEnrollmentAdmin(db, authority, resources, log).(*EnrollmentAdmin)
}

// EnrollProvider refuses: binding-based enrollment is retired; routes enroll
// through EnrollProviderRoute.
func (a *EnrollmentAdmin) EnrollProvider(ctx context.Context, request seam.ProviderEnrollment, endpoint seam.SurfaceEndpoint) (seam.ProviderEnrollmentReply, error) {
	var out seam.ProviderEnrollmentReply
	if ctx == nil || a == nil || a.db == nil || a.config == nil || a.resources == nil || a.resources.Activation == nil || a.resources.Runtime == nil || a.resources.Credentials == nil {
		return out, enrollmentError(seam.CodeRouteUnavailable, "enrollment_admin_unavailable")
	}
	if request.ExecutionMode == "" {
		request.ExecutionMode = seam.ExecutionModeOrdinary
	}
	if err := ValidateProviderEnrollment(request); err != nil {
		return out, err
	}
	commandCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	select {
	case a.gate <- struct{}{}:
		defer func() { <-a.gate }()
	case <-commandCtx.Done():
		return out, enrollmentError(seam.CodeCancelled, "enrollment_command_cancelled")
	}
	a.log.Info("new provider binding-based enrollment refused", "module", "config", "command_id", request.CommandID,
		"route_id", request.RouteInstanceID, "cause", "binding_creation_retired")
	return out, retiredBindingCreation()
}

func enrollmentFailureCategory(err error) (string, string) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code), typed.UnderlyingCause.Type
	}
	return string(seam.CodeRouteUnavailable), "activation_error"
}
