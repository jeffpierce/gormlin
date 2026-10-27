package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReplayChildAdmission used to hand back the receipt of an already admitted
// command id. Commands carry no remembered identity any more: a child that was
// admitted is found through ReadChildAdmission by its origin, and admitting the
// same request again admits another child. It always reports "not admitted".
func (s *Store) ReplayChildAdmission(_ context.Context, producer *WorkProducer, input seam.ChildCreateCommand) (*seam.ChildAdmission, error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	if !boundedIdentity(string(input.CommandID), 512) {
		return nil, admissionProtocol("command_identity", "The child command identity is invalid.")
	}
	return nil, nil
}
