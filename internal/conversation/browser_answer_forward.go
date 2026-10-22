package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"time"

	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BrowserAnswerPrime resolves the durable Browser answer and the standing
// destination in one snapshot. It never synthesizes source text.
func (s *Store) BrowserAnswerPrime(ctx context.Context, endpoint seam.SurfaceEndpoint, answerID string, prepare bool) (seam.BrowserAnswerPrimeState, error) {
	var out seam.BrowserAnswerPrimeState
	if s == nil || s.ledger == nil || endpoint.EndpointID == "" || answerID == "" {
		return out, fmt.Errorf("browser answer forward: endpoint and answer are required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	ref, err := browserlibrary.LoadAnswerReferenceTx(ctx, tx, answerID)
	if err != nil {
		return out, err
	}
	if ref == nil {
		return out, catalogError(seam.CodeConversationMissing, "answer_missing", "The Browser answer is closed or unavailable.")
	}
	answer, err := readRetainedAnswerTx(ctx, tx, endpoint, *ref, s.transcriptFiles)
	if err != nil {
		return out, err
	}
	out.AnswerID, out.Source = answerID, answer.Source
	linkByAnswer, err := browserlibrary.LoadAnswerForwardByAnswerTx(ctx, tx, string(endpoint.PrincipalID), answerID)
	if err != nil {
		return out, err
	}
	link, err := browserlibrary.LoadAnswerForwardBySourceTx(ctx, tx, string(endpoint.PrincipalID), ref.ConversationID, ref.OperationID)
	if err != nil {
		return out, err
	}
	if linkByAnswer != nil && link == nil {
		return out, fmt.Errorf("browser answer forward: answer link source is inconsistent")
	}
	if linkByAnswer != nil && link != nil && (link.SourceConversationID != linkByAnswer.SourceConversationID || link.SourceOperationID != linkByAnswer.SourceOperationID || link.AdmittedOperationID != linkByAnswer.AdmittedOperationID) {
		return out, fmt.Errorf("browser answer forward: answer and source links disagree")
	}
	if link != nil && (link.SourceMessageID != answer.Source.MessageID || link.PayloadDigest != answer.PayloadDigest) {
		return out, fmt.Errorf("browser answer forward: source identity does not match its durable link")
	}
	if link != nil {
		out.State, out.Destination, out.OperationID, out.AcceptedAt = "sent", link.Destination, link.AdmittedOperationID, link.AdmittedAt.UTC().Format(time.RFC3339Nano)
		out.OperationState, err = forwardOperationStateTx(ctx, tx, *link)
		return out, err
	}
	out.State = "not_sent"
	route, err := routeTx(ctx, tx)
	if err != nil {
		return out, err
	}
	out.Destination = route.Target
	if !prepare {
		return out, nil
	}
	out.Preparation = &seam.BrowserAnswerPrimePreparation{
		Forward: seam.BrowserAnswerForward{AnswerID: answerID, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision},
		Target:  route,
		Input:   seam.TextContent("Retained Browser answer\nObserved page URL: " + ref.ObservedURL + "\n\n" + answer.Content),
	}
	return out, nil
}

func forwardOperationStateTx(ctx context.Context, q catalogReader, link browserlibrary.AnswerForwardLink) (string, error) {
	var state string
	err := q.QueryRow(ctx, `SELECT state FROM dispatch_intents WHERE operation_id=?
		AND conversation_id=? AND expected_head_id=? AND expected_generation=?`,
		string(link.AdmittedOperationID), string(link.Destination.ConversationID), string(link.Destination.HeadID), link.Destination.Generation).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("browser answer forward: the linked durable admission is unavailable")
	}
	return state, err
}

// admitBrowserAnswerForwardTx is called only after the ordinary GUI fences
// have passed. Its insert shares the dispatch transaction and therefore rolls
// back with the accepted frame on any later admission failure.
func (s *Store) admitBrowserAnswerForwardTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted) error {
	fwd := cmd.BrowserAnswerForward
	if fwd == nil {
		return nil
	}
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return journalError(seam.CodeAttachmentStale, "forward_non_gui", "Browser answer forwarding is available only from a live GUI attachment.")
	}
	ref, err := browserlibrary.LoadAnswerReferenceTx(ctx, tx, fwd.AnswerID)
	if err != nil {
		return err
	}
	if ref == nil {
		return catalogError(seam.CodeConversationMissing, "answer_missing", "The Browser answer is closed or unavailable.")
	}
	answer, err := readRetainedAnswerTx(ctx, tx, cmd.Origin.Endpoint, *ref, s.transcriptFiles)
	if err != nil {
		return err
	}
	route, err := routeTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := checkRoute(route, fwd.StandingRouteID, fwd.ExpectedRouteRevision); err != nil {
		return err
	}
	if route.Target.ConversationID != cmd.ConversationID || route.Target.StandingAgentID != cmd.StandingAgentID ||
		route.Target.HeadID != cmd.ConversationHeadID || route.Target.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeStandingRouteStale, "forward_route_target_changed", "The standing destination changed before Browser answer admission.")
	}
	expected := seam.TextContent("Retained Browser answer\nObserved page URL: " + ref.ObservedURL + "\n\n" + answer.Content)
	if !reflect.DeepEqual(expected, cmd.Input) {
		return journalError(seam.CodeProtocolUnqualified, "forward_input_changed", "The Browser answer input changed before admission.")
	}
	prior, err := browserlibrary.LoadAnswerForwardBySourceTx(ctx, tx, string(cmd.Origin.Endpoint.PrincipalID), ref.ConversationID, ref.OperationID)
	if err != nil {
		return err
	}
	if prior != nil {
		return journalError(seam.CodeConversationActionConflict, "answer_already_forwarded", "This Browser answer already has an admitted destination message.")
	}
	return browserlibrary.InsertAnswerForwardTx(ctx, tx, browserlibrary.AnswerForwardLink{
		PrincipalID: string(cmd.Origin.Endpoint.PrincipalID), SourceConversationID: ref.ConversationID, SourceOperationID: ref.OperationID,
		SourceMessageID: answer.Source.MessageID, PayloadDigest: answer.PayloadDigest, AnswerID: fwd.AnswerID,
		Destination:     seam.ConversationCoordinate{ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID, HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration},
		StandingRouteID: fwd.StandingRouteID, StandingRouteRevision: fwd.ExpectedRouteRevision, AdmittedOperationID: accepted.OperationID, AdmittedAt: accepted.CreatedAt,
	})
}
