package review

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reviewOriginQualifier interface {
	QualifyReviewOriginTx(context.Context, *ledger.WriteTx, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)
}

func feedbackResourceIDTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (seam.OpaqueID, error) {
	if id.Origin.Work != nil && id.Origin.Work.Producer.Kind == "review.feedback" {
		return id.Origin.Work.Producer.ResourceID, nil
	}
	var task string
	query := `SELECT a.task_id FROM conversation_inbox i
	 JOIN work_origins w ON w.work_origin_id=i.item_id
	 JOIN review_actions a ON a.task_id=w.resource_id
		WHERE i.operation_id=? AND i.conversation_id=? AND i.principal_id=? AND i.origin='operator' AND i.source_ref='review feedback'
	 AND w.origin_kind='wake' AND w.producer_kind='review.feedback' AND w.principal_id=?`
	args := []any{string(id.OperationID), string(id.Origin.ConversationID), string(id.Origin.Endpoint.PrincipalID), string(id.Origin.Endpoint.PrincipalID)}
	if selectedItem != "" {
		query += ` AND i.item_id=?`
		args = append(args, string(selectedItem))
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return "", err
		}
		return "", sql.ErrNoRows
	}
	if err = rows.Scan(&task); err != nil {
		return "", err
	}
	if rows.Next() {
		return "", errors.New("review: shared inbox operation contains multiple feedback items; supply feedback_item_id")
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return seam.OpaqueID(task), nil
}

func isFeedbackOriginTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (bool, error) {
	_, err := feedbackResourceIDTx(ctx, tx, id, selectedItem)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) qualifyPublicationTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	if selectedItem != "" {
		return s.qualifyReviewOriginForItemTx(ctx, tx, id, selectedItem)
	}
	isFeedback, err := isFeedbackOriginTx(ctx, tx, id, selectedItem)
	if err != nil {
		return seam.DAGWorkerTarget{}, "", err
	}
	if isFeedback {
		return s.qualifyReviewOriginForItemTx(ctx, tx, id, selectedItem)
	}
	target, err := s.workers.QualifyWorkerTargetTx(ctx, tx, id)
	return target, "", err
}

func rootReviewIdentityTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerIdentity, error) {
	resourceID, err := feedbackResourceIDTx(ctx, tx, id, "")
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return seam.DAGWorkerIdentity{}, err
		}
		return restoreWorkerEndpointTx(ctx, tx, id)
	}
	resource, err := readFeedbackResourceTx(ctx, tx, resourceID)
	if err != nil {
		return seam.DAGWorkerIdentity{}, err
	}
	root := resource.RootIdentity
	if root.Origin.Kind != "work" || root.Origin.Work == nil || root.Origin.Work.Producer.Kind != "dag.run" {
		return seam.DAGWorkerIdentity{}, errors.New("review: feedback root is not an accepted DAG origin")
	}
	return restoreWorkerEndpointTx(ctx, tx, root)
}

func restoreWorkerEndpointTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerIdentity, error) {
	if id.OperationID == "" || id.Origin.Kind != "work" || id.Origin.Work == nil {
		return seam.DAGWorkerIdentity{}, errors.New("review: retained worker endpoint identity is unavailable")
	}
	var raw string
	if err := tx.QueryRow(ctx, `SELECT origin_json FROM dispatch_intents WHERE operation_id=?`, string(id.OperationID)).Scan(&raw); err != nil {
		return seam.DAGWorkerIdentity{}, err
	}
	var saved struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Origin == nil || saved.Origin.Work == nil || saved.Endpoint.PrincipalID == "" {
		return seam.DAGWorkerIdentity{}, errors.New("review: retained worker endpoint evidence is invalid")
	}
	providedOrigin, savedOrigin := id.Origin, *saved.Origin
	providedOrigin.Endpoint, savedOrigin.Endpoint = seam.SurfaceEndpoint{}, seam.SurfaceEndpoint{}
	if !reflect.DeepEqual(providedOrigin, savedOrigin) || (id.Origin.Endpoint.EndpointID != "" && id.Origin.Endpoint != saved.Endpoint) {
		return seam.DAGWorkerIdentity{}, errors.New("review: retained worker endpoint does not match the accepted origin")
	}
	id.Origin.Endpoint = saved.Endpoint
	return id, nil
}

func (s *Store) qualifyReviewOriginTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	return s.qualifyReviewOriginForItemTx(ctx, tx, id, "")
}

func (s *Store) qualifyReviewOriginForItemTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	var target seam.DAGWorkerTarget
	if s == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return target, "", errors.New("review: missing origin transaction")
	}
	qualifier, ok := s.workers.(reviewOriginQualifier)
	if !ok {
		return target, "", errors.New("review: DAG review origin authority is unavailable")
	}
	resourceID, err := feedbackResourceIDTx(ctx, tx, id, selectedItem)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) && selectedItem == "" {
			id, err = restoreWorkerEndpointTx(ctx, tx, id)
			if err != nil {
				return target, "", err
			}
			target, err = qualifier.QualifyReviewOriginTx(ctx, tx, id)
			return target, "", err
		}
		return target, "", err
	}
	resource, err := readFeedbackResourceTx(ctx, tx, resourceID)
	if err != nil {
		return target, "", err
	}
	root := resource.RootIdentity
	if root.Origin.Kind != "work" || root.Origin.Work == nil || root.Origin.Work.Producer.Kind != "dag.run" {
		return target, "", errors.New("review: feedback root is not an accepted DAG origin")
	}
	root, err = restoreWorkerEndpointTx(ctx, tx, root)
	if err != nil {
		return target, "", err
	}
	target, err = qualifier.QualifyReviewOriginTx(ctx, tx, root)
	if err != nil {
		return target, "", err
	}
	if resource.Target.RunID != target.RunID || resource.Target.TaskID != target.TaskID || resource.Target.AttemptID != target.AttemptID ||
		resource.Producer.PrincipalID != target.PrincipalID || resource.Producer.ConversationID != target.Child.ConversationID ||
		resource.Producer.StandingAgentID != target.Child.StandingAgentID || id.Origin.Endpoint.PrincipalID != target.PrincipalID ||
		id.Origin.ConversationID != target.Child.ConversationID || id.StandingAgentID != target.StandingAgentID {
		return target, "", errors.New("review: feedback continuation no longer matches its proposing work")
	}
	var parentState, parentDigest string
	var parentRevision int64
	if err = tx.QueryRow(ctx, `SELECT state,revision,json_extract(snapshot_json,'$.snapshot.digest') FROM review_proposals WHERE proposal_id=? AND principal_id=?`, string(resource.Command.ProposalID), string(target.PrincipalID)).Scan(&parentState, &parentRevision, &parentDigest); err != nil {
		return target, "", err
	}
	if parentState != "changes_requested" || parentRevision != resource.Command.Revision+1 || parentDigest != resource.Command.Digest {
		return target, "", errors.New("review: feedback proposal has no retained request for changes")
	}
	return qualifyFeedbackAcceptance(ctx, tx, s, id, selectedItem, resource, target)
}

func qualifyFeedbackAcceptance(ctx context.Context, tx *ledger.WriteTx, store *Store, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID, resource FeedbackResource, target seam.DAGWorkerTarget) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	fail := func() (seam.DAGWorkerTarget, seam.OpaqueID, error) {
		return target, "", errors.New("review: feedback acceptance does not match its retained inbox item and shared operation")
	}
	if store == nil || store.conversations == nil || resource.Delivery.WorkOriginID == "" || id.OperationID == "" {
		return fail()
	}
	if err := verifyCurrentReviewExecutionTx(ctx, tx, id, target); err != nil {
		return fail()
	}
	producer, err := store.conversations.NewWorkProducer(ctx, resource.Producer, func(vctx context.Context, vtx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if got != resource.Producer || revision != 1 {
			return errors.New("review: feedback producer identity changed")
		}
		return nil
	})
	if err != nil {
		return target, "", err
	}
	delivery, err := store.conversations.ReadInboxWakeWriteTx(ctx, tx, producer, resource.Delivery.WorkOriginID)
	if err != nil {
		return target, "", err
	}
	if delivery.Item.ItemID != resource.Delivery.WorkOriginID || delivery.Item.ConversationID != target.Child.ConversationID ||
		delivery.Item.Origin != "operator" || delivery.Item.SourceRef != "review feedback" ||
		delivery.Item.OperationID != id.OperationID || delivery.Accepted == nil {
		return fail()
	}
	if selectedItem != "" && selectedItem != delivery.Item.ItemID {
		return fail()
	}
	if !sameContent(delivery.Item.Content, reviewFeedbackContent(resource.Command)) && delivery.Item.EditedBy != resource.Producer.PrincipalID {
		return fail()
	}
	accepted := delivery.Accepted
	if accepted.OperationID != id.OperationID || accepted.State != seam.AcceptanceAccepted || accepted.ConversationID != target.Child.ConversationID ||
		accepted.StandingAgentID != target.Child.StandingAgentID || accepted.ConfigRevision.String() != id.ConfigRevision.String() {
		return fail()
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if err != nil || revision == 0 || accepted.ExpectedConversationGeneration < 0 || accepted.ConversationHeadID == "" {
		return fail()
	}
	if delivery.Result != nil && (delivery.Result.OperationID != accepted.OperationID || delivery.Result.ReceiptID != accepted.ReceiptID ||
		delivery.Result.ConversationID != accepted.ConversationID || delivery.Result.StandingAgentID != accepted.StandingAgentID) {
		return fail()
	}
	target.WorkOriginID = resource.Delivery.WorkOriginID
	target.InvocationID = ""
	target.OperationID = accepted.OperationID
	target.ConfigRevision = revision
	target.Child = seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID,
		HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	return target, resource.Command.ProposalID, nil
}

func sameContent(a, b seam.Content) bool {
	left, err1 := json.Marshal(a)
	right, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(left, right)
}
