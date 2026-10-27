package conversation

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// JobResultReadTx is implemented by jobs.Store. It reads the source result
// and immutable JobProducer through the caller's existing writer.
type JobResultReadTx func(context.Context, *ledger.WriteTx, seam.OpaqueID) (seam.JobResultOutboxRecord, seam.JobProducer, error)

// JobResultPublisher is the conversation-owned publication authority.
type JobResultPublisher struct {
	store  *Store
	readTx JobResultReadTx
}

var _ seam.JobResultPublisher = (*JobResultPublisher)(nil)

func NewJobResultPublisher(store *Store, readTx JobResultReadTx) *JobResultPublisher {
	return &JobResultPublisher{store: store, readTx: readTx}
}

func (p *JobResultPublisher) PublishJobResult(ctx context.Context, resultID seam.OpaqueID, currentRevision uint64) (out seam.JobResultPublication, err error) {
	if p == nil || p.store == nil || p.readTx == nil || resultID == "" {
		return out, admissionProtocol("job_result_publisher", "The job result publication authority is unavailable.")
	}
	jobPublishMu.Lock()
	defer jobPublishMu.Unlock()
	work.mu.Lock()
	saved, published := work.publications[resultID]
	work.mu.Unlock()
	if published {
		p.store.log.Debug("conversation.job_result.publication_replayed", "module", "conversation", "result_id", resultID, "wake_origin_id", saved.Wake.WorkOriginID)
		return saved, nil
	}
	if currentRevision == 0 {
		return out, admissionProtocol("job_result_revision", "The current configuration revision is unavailable.")
	}
	record, inputProducer, err := p.readTx(ctx, nil, resultID)
	if err != nil {
		return out, err
	}
	if record.ResultID != resultID || (record.State != seam.JobResultPending && record.State != seam.JobResultHeld) {
		return out, admissionConflict("job_result_state", "The job result is not publishable.")
	}
	qualified, parent, err := p.store.qualifyJobProducerTx(ctx, nil, inputProducer)
	if err != nil {
		return out, err
	}
	if err := validateJobResultSource(record.Result, qualified, parent); err != nil {
		return out, err
	}
	current, err := coordinateTx(ctx, nil, parent.Conversation.ConversationID)
	if err != nil {
		return out, err
	}
	if current.StandingAgentID != parent.Conversation.StandingAgentID {
		return out, admissionConflict("job_result_standing", "The parent standing agent changed.")
	}
	input, err := jobResultInput(record.Result)
	if err != nil {
		return out, err
	}
	wake := seam.WakeCreateCommand{
		CommandID: resultID, ProducerRevision: 1,
		ParentWorkOriginID: parent.ParentWorkOriginID,
		Source:             current, Destination: current,
		Binding: parent.Binding, RouteModel: parent.RouteModel, ExpectedConfigRevision: currentRevision, Input: input,
		InboxOrigin: "job", InboxSourceRef: "job " + string(record.Result.Source.JobID),
	}
	producer, err := p.store.resultProducer(ctx, qualified)
	if err != nil {
		return out, err
	}
	wakeAdmission, err := p.store.AdmitInboxWakeTx(ctx, nil, producer, wake)
	if err != nil {
		return out, err
	}
	out = seam.JobResultPublication{
		ResultID: resultID, ReceiptID: seam.NewOpaqueID(), Wake: wakeAdmission, CreatedAt: time.Now().UTC(),
	}
	work.mu.Lock()
	work.publications[resultID] = out
	work.mu.Unlock()
	p.store.log.Info("conversation.job_result.published", "module", "conversation", "result_id", resultID,
		"wake_origin_id", wakeAdmission.WorkOriginID, "job_id", record.Result.Source.JobID, "config_revision", currentRevision)
	return out, nil
}

// jobPublishMu makes publishing one job result exactly once in this process.
var jobPublishMu sync.Mutex

func (s *Store) resultProducer(ctx context.Context, producer seam.JobProducer) (*WorkProducer, error) {
	identity := seam.WorkProducerIdentity{
		Kind: MessageWorkProducerKind, ResourceID: producer.OperationID,
		PrincipalID: producer.PrincipalID, StandingAgentID: producer.StandingAgentID,
		ConversationID: producer.ConversationID,
	}
	return s.NewWorkProducer(ctx, identity, func(ctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return producerUnavailable("job_result_producer_revision")
		}
		actual, _, err := readMessageWorkResource(ctx, nil, producer.OperationID)
		if err != nil {
			return err
		}
		if actual != got {
			return producerUnavailable("job_result_producer_identity")
		}
		return nil
	})
}

func producerKeyFor(producer seam.JobProducer) string {
	identity := seam.WorkProducerIdentity{
		Kind: MessageWorkProducerKind, ResourceID: producer.OperationID,
		PrincipalID: producer.PrincipalID, StandingAgentID: producer.StandingAgentID,
		ConversationID: producer.ConversationID,
	}
	key, _ := producerKey(identity)
	return key
}
