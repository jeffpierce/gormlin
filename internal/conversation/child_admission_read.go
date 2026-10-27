package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildAdmission reads the admitted child through the same opaque producer
// scope. It intentionally does not validate current resource, parent head,
// config, or attachment liveness.
func (s *Store) ReadChildAdmission(ctx context.Context, producer *WorkProducer, originID seam.OpaqueID) (out seam.ChildAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation: child admission read refused", "module", "conversation", "work_origin_id", safeLogID(originID),
				"code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if originID == "" || len(originID) > 512 {
		return out, admissionProtocol("origin_id_shape", "The work origin identity is invalid.")
	}
	rec, ok, err := s.childOrigin(originID)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, conversationMissing("work_origin_missing")
	}
	out = rec.Admission
	if out.SchemaVersion != seam.ChildAdmissionSchema || out.Producer != producer.identity || out.WorkOriginID != originID {
		return seam.ChildAdmission{}, producerUnavailable("producer_scope_mismatch")
	}
	s.log.Info("conversation: child admission read", "module", "conversation",
		"work_origin_id", out.WorkOriginID, "command_id", out.CommandID, "producer_revision", out.ProducerRevision)
	return out, nil
}
