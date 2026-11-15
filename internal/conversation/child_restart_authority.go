package conversation

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// restartChildAuthority is minted only when the host enumerates a boot-loaded
// child. It cannot be constructed from serialized producer IDs.
type restartChildAuthority struct {
	store     *Store
	admission seam.ChildAdmission
}

func (s *Store) qualifyRestartChild(ctx context.Context, candidate ChildRestartCandidate) error {
	authority := candidate.authority
	if authority == nil || authority.store != s || authority.admission.WorkOriginID != candidate.Origin || authority.admission.Producer.Kind != MessageWorkProducerKind {
		return producerUnavailable("restart_producer_authority")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := s.children()
	if err != nil {
		return err
	}
	st.mu.Lock()
	record, found := st.origins[candidate.Origin]
	_, boot := st.bootOrigins[candidate.Origin]
	st.mu.Unlock()
	if !found || !boot || !reflect.DeepEqual(record.Admission, authority.admission) {
		return producerUnavailable("restart_child_changed")
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(candidate.Origin))
	if err != nil {
		return err
	}
	var retained childOriginRecord
	if archived || job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil ||
		validateArchiveChildRecord(job, retained) != nil || !reflect.DeepEqual(retained.Admission, authority.admission) || !reflect.DeepEqual(retained.Command, record.Command) {
		return producerUnavailable("restart_child_changed")
	}
	return nil
}

// OpenRestartedMessageProducer requires an opaque boot-child candidate and
// revalidates the original producer and active assignment for each use.
func (s *Store) OpenRestartedMessageProducer(lifetime context.Context, candidate ChildRestartCandidate) (*WorkProducer, error) {
	if err := s.qualifyRestartChild(lifetime, candidate); err != nil {
		return nil, err
	}
	identity := candidate.authority.admission.Producer
	revision := candidate.authority.admission.ProducerRevision
	return s.NewWorkProducer(lifetime, identity, func(ctx context.Context, actual seam.WorkProducerIdentity, requested int64) error {
		if actual != identity || requested != revision {
			return producerUnavailable("restart_producer_identity")
		}
		return s.qualifyRestartChild(ctx, candidate)
	})
}
