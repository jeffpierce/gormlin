package seam

// SameLiveStopOwner permits progress within one accepted operation without
// authorizing a different conversation, message, principal or host lifetime.
func SameLiveStopOwner(a, b LiveControlTarget) bool {
	return a.OperationID != "" && a.OperationID == b.OperationID &&
		a.PrincipalID == b.PrincipalID && a.TraceID == b.TraceID &&
		a.AcceptedCommandID == b.AcceptedCommandID && a.AcceptedReceiptID == b.AcceptedReceiptID &&
		a.Conversation == b.Conversation && a.MessageID == b.MessageID &&
		a.MessageGeneration == b.MessageGeneration && a.BootEpoch == b.BootEpoch
}
