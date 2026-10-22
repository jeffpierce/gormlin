package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	if p == nil || p.store == nil || p.store.ledger == nil || p.readTx == nil || resultID == "" {
		return out, admissionProtocol("job_result_publisher", "The job result publication authority is unavailable.")
	}
	tx, err := p.store.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var saved string
	err = tx.QueryRow(ctx, "SELECT publication_json FROM job_result_publications WHERE result_id=?", string(resultID)).Scan(&saved)
	if err == nil {
		out, err = readJobPublication(saved, resultID)
		if err != nil {
			return out, err
		}
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if currentRevision == 0 {
		return out, admissionProtocol("job_result_revision", "The current configuration revision is unavailable.")
	}
	record, inputProducer, err := p.readTx(ctx, tx, resultID)
	if err != nil {
		return out, err
	}
	if record.ResultID != resultID || (record.State != seam.JobResultPending && record.State != seam.JobResultHeld) {
		return out, admissionConflict("job_result_state", "The job result is not publishable.")
	}
	qualified, parent, err := p.store.qualifyJobProducerTx(ctx, tx, inputProducer)
	if err != nil {
		return out, err
	}
	if err := validateJobResultSource(record.Result, qualified, parent); err != nil {
		return out, err
	}
	current, err := coordinateTx(ctx, tx, parent.Conversation.ConversationID)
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
	wakeAdmission, err := p.store.AdmitInboxWakeTx(ctx, tx, producer, wake)
	if err != nil {
		return out, err
	}
	out = seam.JobResultPublication{
		ResultID: resultID, ReceiptID: seam.NewOpaqueID(), Wake: wakeAdmission, CreatedAt: time.Now().UTC(),
	}
	publicationJSON, err := json.Marshal(out)
	if err != nil || len(publicationJSON) > maxJournalPayload {
		return out, admissionProtocol("job_result_publication_bounds", "The job result publication exceeds its bound.")
	}
	resultJSON, err := json.Marshal(record.Result)
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(resultJSON)
	requestDigest := hex.EncodeToString(sum[:])
	_, err = tx.Exec(ctx, "INSERT INTO job_result_publications(result_id,command_id,producer_key,request_digest,wake_origin_id,publication_json,created_at) VALUES(?,?,?,?,?,?,?)",
		string(resultID), string(resultID), producerKeyFor(qualified), requestDigest, string(wakeAdmission.WorkOriginID), string(publicationJSON), out.CreatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) resultProducer(ctx context.Context, producer seam.JobProducer) (*WorkProducer, error) {
	identity := seam.WorkProducerIdentity{
		Kind: MessageWorkProducerKind, ResourceID: producer.OperationID,
		PrincipalID: producer.PrincipalID, StandingAgentID: producer.StandingAgentID,
		ConversationID: producer.ConversationID,
	}
	return s.NewWorkProducer(ctx, identity, func(ctx context.Context, tx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return producerUnavailable("job_result_producer_revision")
		}
		actual, _, err := readMessageWorkResource(ctx, tx, producer.OperationID)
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

func readJobPublication(raw string, resultID seam.OpaqueID) (seam.JobResultPublication, error) {
	var out seam.JobResultPublication
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &out) != nil ||
		out.ResultID != resultID || out.Wake.WorkOriginID == "" || out.Wake.CommandID != resultID {
		return out, admissionProtocol("job_result_publication_corrupt", "The saved job result publication is invalid.")
	}
	return out, nil
}
