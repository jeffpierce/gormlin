package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// JobResultRead is implemented by jobs.Store. It reads the source result
// and immutable JobProducer for the publisher.
type JobResultRead func(context.Context, seam.OpaqueID) (seam.JobResultOutboxRecord, seam.JobProducer, bool, error)

// JobResultPublisher is the conversation-owned publication authority.
type JobResultPublisher struct {
	store  *Store
	reader JobResultRead
}

var _ seam.JobResultPublisher = (*JobResultPublisher)(nil)

func NewJobResultPublisher(store *Store, reader JobResultRead) *JobResultPublisher {
	return &JobResultPublisher{store: store, reader: reader}
}

func (p *JobResultPublisher) PublishJobResult(ctx context.Context, resultID seam.OpaqueID, currentRevision uint64) (out seam.JobResultPublication, err error) {
	if p == nil || p.store == nil || p.reader == nil || resultID == "" {
		return out, admissionProtocol("job_result_publisher", "The job result publication authority is unavailable.")
	}
	jobPublishMu.Lock()
	defer jobPublishMu.Unlock()
	if currentRevision == 0 {
		return out, admissionProtocol("job_result_revision", "The current configuration revision is unavailable.")
	}
	record, inputProducer, sourceQualified, err := p.reader(ctx, resultID)
	if err != nil {
		return out, err
	}
	if record.ResultID != resultID || (record.State != seam.JobResultPending && record.State != seam.JobResultHeld) {
		return out, admissionConflict("job_result_state", "The job result is not publishable.")
	}
	qualified, parent, err := p.store.recoverJobProducer(ctx, inputProducer, record.Result.Parent, sourceQualified, record.Result.Source)
	if err != nil {
		return out, err
	}
	return p.store.publishDurableJobResult(ctx, record, qualified, parent, currentRevision)
}

// jobPublishMu makes publishing one job result exactly once in this process.
var jobPublishMu sync.Mutex

func (s *Store) resultProducer(ctx context.Context, producer seam.JobProducer) (*WorkProducer, error) {
	identity := seam.WorkProducerIdentity{
		Kind: MessageWorkProducerKind, ResourceID: producer.OperationID,
		PrincipalID: producer.PrincipalID, StandingAgentID: producer.StandingAgentID,
		ConversationID: producer.ConversationID,
	}
	return s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
}
