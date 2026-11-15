package seam

// MessageCommandReservation is a host-only provisional command owner. It is
// not serialized and grants no page, provider, or durable-ledger authority.
type MessageCommandReservation interface {
	BindOperation(operationID OpaqueID) error
	MarkPossibleEffect(operationID OpaqueID) error
	EffectState(operationID OpaqueID) string
	Finish(completed bool)
}
