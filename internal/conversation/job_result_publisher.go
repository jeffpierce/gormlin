package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// JobResultPublisher is the conversation-owned publication authority.
type JobResultPublisher struct {
	store *Store
	jobs  *jobs.Store
	// Only an offline conversion can reach these pre-queue items. Remember
	// the limit for this run so periodic recovery never repeats that read.
	offline map[seam.OpaqueID]bool // guarded by jobPublishMu
}

var _ seam.JobResultPublisher = (*JobResultPublisher)(nil)

func NewJobResultPublisher(store *Store, source *jobs.Store) *JobResultPublisher {
	store.enrollJobResult = source.EnrollQueuedJobResult
	p := &JobResultPublisher{store: store, jobs: source}
	source.SetLegacyJobWakeImporter(p.importLegacyJobWake)
	return p
}

func (p *JobResultPublisher) PublishJobResult(ctx context.Context, resultID seam.OpaqueID, currentRevision uint64) (out seam.JobResultPublication, err error) {
	if p == nil || p.store == nil || p.jobs == nil || resultID == "" {
		return out, admissionProtocol("job_result_publisher", "The job result publication authority is unavailable.")
	}
	jobPublishMu.Lock()
	defer jobPublishMu.Unlock()
	if currentRevision == 0 {
		return out, admissionProtocol("job_result_revision", "The current configuration revision is unavailable.")
	}
	if err = p.store.restoreBeforeTransfer(ctx, func(r *inboxReplay) bool {
		return r.Job != nil && (r.Admission == nil || r.Admission.CommandID == resultID)
	}); err != nil {
		return out, &seam.JobResultRetentionError{Err: err}
	}
	if queued, found := p.store.queuedJobPublication(resultID); found {
		return queued, nil
	}
	record, producer, err := p.jobs.ReadJobResultSource(ctx, resultID)
	if err != nil {
		return out, err
	}
	if record.ResultID != resultID || (record.State != seam.JobResultPending && record.State != seam.JobResultHeld) {
		return out, admissionConflict("job_result_state", "The job result is not publishable.")
	}
	return p.store.publishDurableJobResult(ctx, record, producer, record.Result.Parent, currentRevision)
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
