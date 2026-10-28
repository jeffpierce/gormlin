package providerhost

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type connectionOperation struct{ cancel context.CancelFunc }

// Tracking begins before lane dispatch, so cancellation also reaches queued work.
func (a *EnrollmentAdmin) TrackConnection(id seam.OpaqueID, _ seam.SurfaceEndpoint) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	op := &connectionOperation{cancel}
	key := id
	a.operationsMu.Lock()
	if a.operations == nil {
		a.operations = map[seam.OpaqueID]map[*connectionOperation]struct{}{}
	}
	if a.operations[key] == nil {
		a.operations[key] = map[*connectionOperation]struct{}{}
	}
	a.operations[key][op] = struct{}{}
	a.operationsMu.Unlock()
	return ctx, func() {
		cancel()
		a.operationsMu.Lock()
		delete(a.operations[key], op)
		if len(a.operations[key]) == 0 {
			delete(a.operations, key)
		}
		a.operationsMu.Unlock()
	}
}
func (a *EnrollmentAdmin) cancelConnections() {
	a.operationsMu.Lock()
	defer a.operationsMu.Unlock()
	for _, group := range a.operations {
		for op := range group {
			op.cancel()
		}
	}
}
func (a *EnrollmentAdmin) CancelConnection(ctx context.Context, id seam.OpaqueID, _ seam.SurfaceEndpoint) (seam.ConnectionCancelReply, error) {
	out := seam.ConnectionCancelReply{SchemaVersion: seam.ProviderRouteEnrollmentSchema, CommandID: id, Status: "not_running"}
	if !enrollmentText(string(id)) {
		return out, enrollmentError(seam.CodeProtocolUnqualified, "enrollment_cancel_identity_invalid")
	}
	a.operationsMu.Lock()
	group := a.operations[id]
	for op := range group {
		op.cancel()
	}
	active := len(group) > 0
	a.operationsMu.Unlock()
	if active {
		out.Status = "requested"
		a.log.Info("provider connection cancellation requested", "module", "providerhost", "command_id", id)
		return out, nil
	}
	// Nothing running here and no stored command: nothing to cancel or look up.
	a.log.Info("provider connection cancellation found nothing running", "module", "providerhost", "command_id", id)
	return out, nil
}
func connectionContext(parent, operation context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(operation, cancel)
	if operation.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}
