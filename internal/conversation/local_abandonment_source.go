package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// LocalAbandonmentSource reads the completed local action for the selected
// operation. It never contacts the provider or infers a remote result.
func (s *Store) LocalAbandonmentSource(operationID seam.OpaqueID) (seam.ChildResultSource, bool) {
	return localAbandonmentSource(operationID)
}

func localAbandonmentSource(operationID seam.OpaqueID) (seam.ChildResultSource, bool) {
	if native, ok := completedNativeAbandonment(operationID); ok {
		return seam.ChildResultSource{Kind: childSourceNativeAbandon, OperationID: operationID, ReceiptID: native.ReceiptID}, true
	}
	if ordinary, ok := orphanReleaseForSource(operationID); ok && ordinary.Complete {
		return seam.ChildResultSource{Kind: childSourceOrdinaryAbandon, OperationID: operationID, ReceiptID: ordinary.Reply.ReceiptID}, true
	}
	return seam.ChildResultSource{}, false
}
