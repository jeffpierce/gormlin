package codex

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TransportFactory creates the app-server transport owned by one Dispatch.
// The returned transport is closed by the dispatch adapter after that turn,
// so concurrent operations never share a mutable connection or notification
// stream. The factory must preserve the binding's credential/profile affinity;
// it does not receive a binding because the caller has already selected it.
type TransportFactory func() (Transport, error)

// FactoryAdapter keeps the ProviderAdapter registry stable while moving the
// mutable Codex connection to operation scope. New remains available for
// focused callers that already own a transport; production composition uses
// NewFactory below.
type FactoryAdapter struct {
	bindingID seam.OpaqueID
	factory   TransportFactory
	log       *slog.Logger
}

// NewFactory constructs a Codex adapter whose every Dispatch acquires and
// releases its own transport. The adapter itself is immutable and safe to
// register for concurrent operations.
func NewFactory(bindingID seam.OpaqueID, factory TransportFactory, log *slog.Logger) *FactoryAdapter {
	if log == nil {
		log = slog.Default()
	}
	return &FactoryAdapter{bindingID: bindingID, factory: factory, log: log}
}

// BindingID implements seam.ProviderAdapter.
func (a *FactoryAdapter) BindingID() seam.OpaqueID { return a.bindingID }

// SupportsImageInput is propagated through the operation-scoped transport
// factory to the Codex adapter used by each dispatch.
func (*FactoryAdapter) SupportsImageInput() bool { return true }

// Dispatch acquires no connection until the accepted operation is ready to
// dispatch. Adapter.Dispatch owns the matching Close, including cancellation
// and turn-start failures, so one operation cannot close a sibling's process.
func (a *FactoryAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if a.factory == nil {
		return seam.DispatchOutcome{}, fmt.Errorf("codex: transport factory is nil")
	}
	transport, err := a.factory()
	if err != nil {
		return seam.DispatchOutcome{}, fmt.Errorf("codex: acquire transport: %w", err)
	}
	if transport == nil {
		return seam.DispatchOutcome{}, fmt.Errorf("codex: transport factory returned nil")
	}
	return New(a.bindingID, transport, a.log).Dispatch(ctx, req, sink)
}
