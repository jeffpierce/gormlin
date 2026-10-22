package providerruntime

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	defaultRetireTimeout = 2 * time.Second
)

func New(options Options) *Registry {
	log := options.Logger
	if log == nil {
		log = slogDefault()
	}
	clock := options.Clock
	if clock == nil {
		clock = time.Now
	}
	timeout := options.RetireTimeout
	if timeout <= 0 {
		timeout = defaultRetireTimeout
	}
	r := &Registry{
		gate: make(chan struct{}, 1), log: log, clock: clock,
		retireTimeout:   timeout,
		active:          make(map[seam.OpaqueID]PreparedBinding),
		activeResources: make(map[ResourceKey]*resourceState),
		resources:       make(map[ResourceKey]*resourceState),
		routeFences:     make(map[seam.OpaqueID]int),
		candidates:      make(map[*Candidate]struct{}),
		retireWake:      make(chan struct{}, 1), retireDone: make(chan struct{}),
	}
	go r.retireLoop()
	return r
}

func slogDefault() *slog.Logger {
	return slog.Default()
}

func validateBinding(b PreparedBinding) error {
	c := b.Binding
	for name, value := range map[string]string{
		"model_binding_id": string(c.ModelBindingID), "account_id": string(c.AccountID),
		"route_instance_id": string(c.RouteInstanceID), "route_type_id": string(c.RouteTypeID),
		"vendor_model_id": c.VendorModelID, "credential_reference_id": string(b.CredentialReference),
		"vendor_id": b.Metadata.VendorID, "billing_lane_id": b.Metadata.BillingLaneID,
		"intended_class": b.Metadata.IntendedClass,
	} {
		if value == "" {
			return runtimeError("ERR-RUNTIME-BINDING-INCOMPLETE", name+" is required")
		}
	}
	if c.RouteGeneration <= 0 || b.CredentialGeneration <= 0 {
		return runtimeError("ERR-RUNTIME-GENERATION-INVALID", "route and credential generations must be positive")
	}
	if (b.PinID == "") != (b.PinRevision == 0) || b.PinRevision < 0 || len(b.PinID) > 256 {
		return runtimeError("ERR-RUNTIME-SUBJECT-PIN", "subject pin identity and revision must form a bounded coordinate")
	}
	if !c.ExecutionMode.Valid() {
		return runtimeError("ERR-RUNTIME-MODE-INVALID", "execution mode is unsupported")
	}
	switch b.Metadata.IntendedClass {
	case "subscription", "metered-api", "local":
	default:
		return runtimeError("ERR-RUNTIME-BILLING-CLASS", "intended class is not explicit")
	}
	switch b.ExpectedAuthClass {
	case seam.AuthClassSubscriptionOAuth, seam.AuthClassAPIKey, seam.AuthClassLocalPolicy, seam.AuthClassDelegatedAccount:
	default:
		return runtimeError("ERR-RUNTIME-AUTH-CLASS", "expected auth class is not explicit")
	}
	if b.Adapter == nil || b.Credential == nil {
		return runtimeError("ERR-RUNTIME-CAPABILITY-MISSING", "adapter and credential handle are required")
	}
	if b.Adapter.BindingID() != c.ModelBindingID {
		return runtimeError("ERR-RUNTIME-ADAPTER-BINDING", "adapter binding does not match coordinate")
	}
	if err := validateNativeHome(b); err != nil {
		return err
	}
	if b.Credential.ReferenceID() != b.CredentialReference ||
		b.Credential.Generation() != b.CredentialGeneration ||
		b.Credential.AuthClass() != b.ExpectedAuthClass {
		return runtimeError("ERR-RUNTIME-CREDENTIAL-MISMATCH", "credential handle does not match expected identity")
	}
	return nil
}

func resourceKey(b seam.BindingCoordinate) ResourceKey {
	return ResourceKey{RouteInstanceID: b.RouteInstanceID, Generation: b.RouteGeneration}
}

func sameKey(a, b ResourceKey) bool {
	return a.RouteInstanceID == b.RouteInstanceID && a.Generation == b.Generation
}

func sortedKeys(m map[ResourceKey]*resourceState) []ResourceKey {
	out := make([]ResourceKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RouteInstanceID != out[j].RouteInstanceID {
			return out[i].RouteInstanceID < out[j].RouteInstanceID
		}
		return out[i].Generation < out[j].Generation
	})
	return out
}

type routeIdentity struct{ account, routeType seam.OpaqueID }

func copyBindingMap(in []PreparedBinding) (map[seam.OpaqueID]PreparedBinding, error) {
	out := make(map[seam.OpaqueID]PreparedBinding, len(in))
	for _, b := range in {
		if err := validateBinding(b); err != nil {
			return nil, err
		}
		if _, exists := out[b.Binding.ModelBindingID]; exists {
			return nil, runtimeError("ERR-RUNTIME-BINDING-DUPLICATE", "model binding is repeated")
		}
		out[b.Binding.ModelBindingID] = copyBinding(b)
	}
	routes := make(map[ResourceKey]routeIdentity)
	generations := make(map[seam.OpaqueID]int)
	for _, b := range out {
		if generation, exists := generations[b.Binding.RouteInstanceID]; exists && generation != b.Binding.RouteGeneration {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-GENERATION", "one candidate cannot select two generations of the same route")
		}
		generations[b.Binding.RouteInstanceID] = b.Binding.RouteGeneration
		key := resourceKey(b.Binding)
		identity := routeIdentity{account: b.Binding.AccountID, routeType: b.Binding.RouteTypeID}
		if prior, exists := routes[key]; exists && prior != identity {
			return nil, runtimeError("ERR-RUNTIME-ROUTE-IDENTITY", "bindings sharing a route generation disagree on account or route type")
		}
		routes[key] = identity
	}
	return out, nil
}

func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
