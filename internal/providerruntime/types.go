package providerruntime

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ResourceKey struct {
	RouteInstanceID seam.OpaqueID
	Generation      int
}

type ResourceOwner struct {
	Key   ResourceKey
	Close func(context.Context) error
}

type RouteResource struct {
	Key                  ResourceKey
	AccountID            seam.OpaqueID
	RouteType            seam.OpaqueID
	CredentialReference  seam.CredentialReferenceID
	CredentialGeneration int64
	Credential           seam.CredentialHandle
	CredentialExpiresAt  *time.Time
	DiscoverModels       func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error)
	AdapterForModel      func(seam.BindingCoordinate) (seam.ProviderAdapter, error)
}

type RouteSnapshot struct {
	Key                  ResourceKey
	AccountID            seam.OpaqueID
	RouteType            seam.OpaqueID
	CredentialReference  seam.CredentialReferenceID
	CredentialGeneration int64
	CredentialExpiresAt  *time.Time
}

type RouteLease struct {
	registry *Registry
	resource *resourceState
	once     sync.Once
}

func (l *RouteLease) Snapshot() RouteSnapshot {
	if l == nil || l.resource == nil {
		return RouteSnapshot{}
	}
	return routeSnapshotOf(l.resource)
}

func (l *RouteLease) Credential() seam.CredentialHandle {
	if l == nil || l.resource == nil {
		return nil
	}
	return l.resource.credential
}

func (l *RouteLease) DiscoverModels(ctx context.Context) (seam.ProviderModelList, error) {
	if l == nil || l.resource == nil || l.resource.discoverModels == nil || l.resource.credential == nil {
		return seam.ProviderModelList{}, runtimeError("ERR-RUNTIME-DISCOVERY-UNAVAILABLE", "route has no model discovery")
	}
	return l.resource.discoverModels(ctx, l.resource.credential)
}

// AdapterForModel uses the route's owned transport for a qualified model.
func (l *RouteLease) AdapterForModel(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
	if l == nil || l.resource == nil || l.resource.adapterForModel == nil {
		return nil, runtimeError("ERR-RUNTIME-ROUTE-DISPATCH-UNAVAILABLE", "route has no model dispatch adapter")
	}
	s := l.resource
	if coordinate.AccountID != s.accountID ||
		coordinate.RouteInstanceID != s.key.RouteInstanceID || coordinate.RouteTypeID != s.routeTypeID ||
		coordinate.RouteGeneration != s.key.Generation || coordinate.VendorModelID == "" || !coordinate.ExecutionMode.Valid() {
		return nil, runtimeError("ERR-RUNTIME-ROUTE-MODEL-IDENTITY", "model coordinate does not match leased route")
	}
	adapter, err := s.adapterForModel(coordinate)
	if err != nil {
		return nil, err
	}
	if adapter == nil || adapter.BindingID() != coordinate.ModelBindingID {
		return nil, runtimeError("ERR-RUNTIME-ROUTE-MODEL-IDENTITY", "route adapter does not match model binding")
	}
	return adapter, nil
}

func (l *RouteLease) Release(ctx context.Context) error {
	if l == nil || l.registry == nil {
		return nil
	}
	l.once.Do(func() { l.registry.releaseRouteLease(l, ctx) })
	return nil
}

type PreparedBinding struct {
	Binding              seam.BindingCoordinate
	NativeHome           seam.NativeHomeAffinity
	Metadata             seam.UsageBindingMetadata
	CredentialReference  seam.CredentialReferenceID
	CredentialGeneration int64
	PinID                string
	PinRevision          int64
	ExpectedAuthClass    seam.AuthClass
	Credential           seam.CredentialHandle
	Adapter              seam.ProviderAdapter
	CredentialExpiresAt  *time.Time
}

type BindingSnapshot struct {
	Binding              seam.BindingCoordinate
	NativeHome           seam.NativeHomeAffinity
	Metadata             seam.UsageBindingMetadata
	CredentialReference  seam.CredentialReferenceID
	CredentialGeneration int64
	PinID                string
	PinRevision          int64
	ExpectedAuthClass    seam.AuthClass
	CredentialExpiresAt  *time.Time
}

type Candidate struct {
	registry    *Registry
	revision    uint64
	bindings    map[seam.OpaqueID]PreparedBinding
	resources   map[ResourceKey]*resourceState
	unavailable map[seam.OpaqueID]RouteUnavailable
	state       candidateState
}

type Lease struct {
	registry *Registry
	binding  PreparedBinding
	resource *resourceState
	once     sync.Once
}

func (l *Lease) Snapshot() BindingSnapshot {
	if l == nil {
		return BindingSnapshot{}
	}
	return snapshotOf(l.binding)
}

func (l *Lease) Adapter() seam.ProviderAdapter {
	if l == nil {
		return nil
	}
	return l.binding.Adapter
}

func (l *Lease) Credential() seam.CredentialHandle {
	if l == nil {
		return nil
	}
	return l.binding.Credential
}

func (l *Lease) Release(ctx context.Context) error {
	if l == nil || l.registry == nil {
		return nil
	}
	l.once.Do(func() { l.registry.releaseLease(l, ctx) })
	return nil
}

type CommitState string

const (
	Committed     CommitState = "committed"
	NotCommitted  CommitState = "not_committed"
	CommitPending CommitState = "pending"
)

type CommitFunc func(context.Context, ActivationProposal) (CommitState, error)

type ActivationProposal struct {
	ExpectedRevision uint64
	NewRevision      uint64
	PriorRouteKeys   []ResourceKey
	NewRouteKeys     []ResourceKey
	ReceiptID        seam.OpaqueID
	At               time.Time
}

type Options struct {
	Logger        *slog.Logger
	Clock         func() time.Time
	RetireTimeout time.Duration
}

type Registry struct {
	mu                sync.Mutex
	gate              chan struct{}
	log               *slog.Logger
	clock             func() time.Time
	retireTimeout     time.Duration
	activeRevision    uint64
	active            map[seam.OpaqueID]PreparedBinding
	activeResources   map[ResourceKey]*resourceState
	activeUnavailable map[seam.OpaqueID]RouteUnavailable
	resources         map[ResourceKey]*resourceState
	routeFences       map[seam.OpaqueID]int
	candidates        map[*Candidate]struct{}
	pending           *pendingActivation
	closed            bool
	retirePending     []*resourceState
	retireWake        chan struct{}
	retireDone        chan struct{}
	recoverRoute      func(context.Context, RouteUnavailable) error
	routeWake         chan struct{} // see RouteChanges
}

type resourceState struct {
	key                  ResourceKey
	owner                ResourceOwner
	accountID            seam.OpaqueID
	routeTypeID          seam.OpaqueID
	credentialReference  seam.CredentialReferenceID
	credentialGeneration int64
	credential           seam.CredentialHandle
	credentialExpiresAt  *time.Time
	discoverModels       func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error)
	adapterForModel      func(seam.BindingCoordinate) (seam.ProviderAdapter, error)
	status               resourceStatus
	active               bool
	candidatePins        int
	leaseCount           int
	retireError          string
}

type pendingActivation struct {
	priorRevision uint64
	candidate     *Candidate
}

type resourceStatus string

const (
	resourceActive   resourceStatus = "active"
	resourceRetiring resourceStatus = "retiring"
	resourceRetired  resourceStatus = "retired"
	resourceFailed   resourceStatus = "retirement_failed"
)

type candidateState string

const (
	candidatePrepared   candidateState = "prepared"
	candidateActivating candidateState = "activating"
	candidatePending    candidateState = "pending"
	candidateConsumed   candidateState = "consumed"
	candidateAborted    candidateState = "aborted"
)

type Error struct {
	Code    string
	Message string
	Cause   string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

func runtimeError(code, message string) *Error { return &Error{Code: code, Message: message} }
