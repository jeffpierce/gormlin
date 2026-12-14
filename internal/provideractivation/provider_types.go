package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providergeneration"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProviderOptions is installed by trusted composition before any admissions.
// Factory must build a fresh owned resource from the supplied captured handle;
// it must not resolve ambient credentials or publish configuration itself.
type ProviderOptions struct {
	Credentials *credentialauthority.Authority
	Generations *providergeneration.Store
	Factory     RouteFactory
	PlanConfig  func(context.Context, config.Snapshot, seam.ConfigApplyCommand) (ProviderCommand, error)
}
type RouteFactory func(context.Context, RoutePreparation) (PreparedRoute, error)
type RoutePreparation struct {
	Route          providerconfig.Route
	ConfigRevision uint64
	Generation     int
	Bindings       []seam.BindingCoordinate
	NativeHome     seam.NativeHomeAffinity
	Credential     credentialauthority.PreparedBindingView
}

// PreparedRoute owns one route resource and one adapter per projected model binding.
// Adapters is an exact binding-ID map: every requested binding appears once, no
// extra key is accepted, and each adapter must report the same BindingID.
// Close remains singular because the route factory owns one shared resource.
type PreparedRoute struct {
	Adapters        map[seam.OpaqueID]seam.ProviderAdapter
	DiscoverModels  func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error)
	AdapterForModel func(seam.BindingCoordinate) (seam.ProviderAdapter, error)
	Close           func(context.Context) error
}

// ProviderCommand is an internal trusted command, not an operator wire schema.
// Credential plans have zero ConfigRevision; this coordinator supplies it.
// GrantRevisions names the exact post-mutation grant revision for every enabled
// binding. Every active reference has exactly one preparation, even if shared.
type ProviderCommand struct {
	Config              config.ProviderCommand
	Credentials         []credentialauthority.ActivationPlan
	GrantRevisions      map[string]int64
	RouteGrantRevisions map[string]map[seam.ExecutionMode]int64
	SubjectIntents      []credentialauthority.SubjectPinIntent
	TargetRoutes        []string
	Excluded            map[string]providerruntime.RouteUnavailable
	// QuietRepeat marks a background route-recovery retry of a failure its
	// owner already reported (providerhost/route_recovery_state.go).
	// This command's own failure logs drop to DEBUG; no decision changes.
	QuietRepeat bool
	control     *config.PreparedControlChange
	material    *credentialauthority.PreparedMaterial
	delta       *ProviderDelta
}

type providerPreparation struct {
	command         ProviderCommand
	prior           config.Snapshot
	next            config.Snapshot
	prepared        *config.PreparedProviderCommand
	reservation     *providergeneration.Reservation
	attempt         seam.OpaqueID
	runtimeExpected uint64
	bootstrap       bool
	retry           *diag.RetryScope // the try this is prepared in (diag.WithRetry), or nil
	reservedRoutes  map[string]bool
	handoff         config.ProviderCommandHandoff
	credentialBatch *credentialauthority.PreparedActivationBatch
	credentials     []*credentialauthority.PreparedCredential
	byReference     map[string]*credentialauthority.PreparedCredential
	candidate       *providerruntime.Candidate
}
type pendingProvider struct {
	settled     bool
	receipt     config.ProviderCommandReceipt
	preparation *providerPreparation
}
