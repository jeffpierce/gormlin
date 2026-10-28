package conversation

import (
	"context"
	"fmt"
	"time"

	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetBrowserLibrary installs the host's one browser library before the store
// is shared; answer references and forward links live in its memory.
func (s *Store) SetBrowserLibrary(library *browserlibrary.Store) {
	s.browserLibrary = library
}

func (s *Store) answerLibrary() (*browserlibrary.Store, error) {
	if s.browserLibrary == nil {
		return nil, fmt.Errorf("browser answer forward: the host composed no browser library")
	}
	return s.browserLibrary, nil
}

// BrowserAnswerPrime resolves the durable Browser answer and the standing
// destination in one snapshot. It never synthesizes source text.
func (s *Store) BrowserAnswerPrime(ctx context.Context, endpoint seam.SurfaceEndpoint, answerID string, prepare bool) (seam.BrowserAnswerPrimeState, error) {
	var out seam.BrowserAnswerPrimeState
	if s == nil || s.ledger == nil || answerID == "" {
		return out, fmt.Errorf("browser answer forward: endpoint and answer are required")
	}
	library, err := s.answerLibrary()
	if err != nil {
		return out, err
	}
	ref, err := library.LoadAnswerReference(ctx, answerID)
	if err != nil {
		return out, err
	}
	if ref == nil {
		return out, catalogError(seam.CodeConversationMissing, "answer_missing", "The Browser answer is closed or unavailable.")
	}
	answer, err := readRetainedAnswerTx(ctx, endpoint, *ref, s.transcriptFiles)
	if err != nil {
		return out, err
	}
	out.AnswerID, out.Source = answerID, answer.Source
	link, err := library.LoadAnswerForwardBySource(ctx, string(endpoint.PrincipalID), ref.ConversationID, ref.OperationID)
	if err != nil {
		return out, err
	}
	if link != nil {
		out.State, out.Destination, out.OperationID, out.AcceptedAt = "sent", link.Destination, link.AdmittedOperationID, link.AdmittedAt.UTC().Format(time.RFC3339Nano)
		out.OperationState, err = forwardOperationStateTx(ctx, *link)
		return out, err
	}
	out.State = "not_sent"
	route, err := routeTx(ctx)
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

func forwardOperationStateTx(ctx context.Context, link browserlibrary.AnswerForwardLink) (string, error) {
	facts, err := readDispatchFacts(ctx, link.AdmittedOperationID)
	if err != nil {
		return "", err
	}
	if !facts.Found || facts.ConversationID != link.Destination.ConversationID ||
		facts.ExpectedHeadID != link.Destination.HeadID || facts.ExpectedGeneration != link.Destination.Generation {
		return "", fmt.Errorf("browser answer forward: the linked admission is unavailable")
	}
	return facts.State, nil
}

func (s *Store) admitBrowserAnswerForwardTx(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	fwd := cmd.BrowserAnswerForward
	if fwd == nil {
		return nil
	}
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return journalError(seam.CodeAttachmentStale, "forward_non_gui", "Browser answer forwarding is available only from a live GUI attachment.")
	}
	library, err := s.answerLibrary()
	if err != nil {
		return err
	}
	ref, err := library.LoadAnswerReference(ctx, fwd.AnswerID)
	if err != nil {
		return err
	}
	if ref == nil {
		return catalogError(seam.CodeConversationMissing, "answer_missing", "The Browser answer is closed or unavailable.")
	}
	answer, err := readRetainedAnswerTx(ctx, cmd.Origin.Endpoint, *ref, s.transcriptFiles)
	if err != nil {
		return err
	}
	route, err := routeTx(ctx)
	if err != nil {
		return err
	}
	if route.Target.ConversationID != cmd.ConversationID || route.Target.StandingAgentID != cmd.StandingAgentID ||
		route.Target.HeadID != cmd.ConversationHeadID || route.Target.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeStandingRouteStale, "forward_route_target_changed", "The standing destination changed before Browser answer admission.")
	}
	prior, err := library.LoadAnswerForwardBySource(ctx, string(cmd.Origin.Endpoint.PrincipalID), ref.ConversationID, ref.OperationID)
	if err != nil {
		return err
	}
	if prior != nil {
		return journalError(seam.CodeConversationActionConflict, "answer_already_forwarded", "This Browser answer already has an admitted destination message.")
	}
	return library.InsertAnswerForward(ctx, browserlibrary.AnswerForwardLink{
		PrincipalID: string(cmd.Origin.Endpoint.PrincipalID), SourceConversationID: ref.ConversationID, SourceOperationID: ref.OperationID,
		SourceMessageID: answer.Source.MessageID, PayloadDigest: answer.PayloadDigest, AnswerID: fwd.AnswerID,
		Destination:     seam.ConversationCoordinate{ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID, HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration},
		StandingRouteID: fwd.StandingRouteID, StandingRouteRevision: fwd.ExpectedRouteRevision, AdmittedOperationID: accepted.OperationID, AdmittedAt: accepted.CreatedAt,
	})
}
