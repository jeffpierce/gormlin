package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One per MessageAuthority. It deliberately does not retain an operation,
// stream, credentials, admission callbacks, or a dispatchUsageObserver.
type nativeUsageRetention struct {
	id    seam.OpaqueID
	store seam.UsageWriter
}

func newNativeUsageRetention(store seam.UsageWriter) *nativeUsageRetention {
	return &nativeUsageRetention{id: seam.NewOpaqueID(), store: store}
}

func (r *nativeUsageRetention) RetentionID() seam.OpaqueID { return r.id }

func (r *nativeUsageRetention) ObserveRetainedNativeUsage(ctx context.Context, id seam.OpaqueID, observation seam.UsageObservation) error {
	if ctx == nil || ctx.Err() != nil || id == "" || observation.ProviderSession == nil {
		return errors.New("retained native usage identity unavailable")
	}
	binder, binds := r.store.(seam.NativeUsageTurnWriter)
	writer, writes := r.store.(seam.LateUsageWriter)
	if !binds || !writes {
		return errors.New("retained native usage authority unavailable")
	}
	// The durable store checks an existing binding rather than accepting a new
	// event as authority to move an attempt to a different native turn.
	if err := binder.BindNativeTurn(ctx, id, *observation.ProviderSession); err != nil {
		return err
	}
	return writer.ObserveLate(ctx, id, observation)
}

func (o *dispatchUsageObserver) NativeUsageRetention() (seam.NativeUsageRetention, error) {
	if o == nil || o.retention == nil || o.id == "" {
		return seam.NativeUsageRetention{}, errors.New("native usage retention unavailable")
	}
	if _, ok := o.retention.store.(seam.NativeUsageTurnWriter); !ok {
		return seam.NativeUsageRetention{}, errors.New("native usage binding unavailable")
	}
	if _, ok := o.retention.store.(seam.LateUsageWriter); !ok {
		return seam.NativeUsageRetention{}, errors.New("native late usage writer unavailable")
	}
	return seam.NativeUsageRetention{AttemptID: o.id, Authority: o.retention}, nil
}
