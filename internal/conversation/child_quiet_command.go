package conversation

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PendingQuietPublicationCommand returns the exact original host-only command
// to its producer, so a retry can retain its original configuration and
// attachment identity. It grants no new publication or provider authority.
func (s *Store) PendingQuietPublicationCommand(ctx context.Context, producer *WorkProducer, observed seam.ChildResultObservation) (seam.ChildResultPublishCommand, bool, error) {
	var empty seam.ChildResultPublishCommand
	if producer == nil {
		return empty, false, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return empty, false, err
	}
	obs, err := s.ReadChildResult(ctx, producer, observed.ResultID)
	if err != nil {
		return empty, false, err
	}
	st, err := s.children()
	if err != nil {
		return empty, false, err
	}
	childPublicationOwners.Lock()
	entry := childPublicationOwners.quietPending[childPublicationOwnerKey{state: st, result: observed.ResultID}]
	if entry == nil {
		childPublicationOwners.Unlock()
		return empty, false, nil
	}
	if (entry.store != s.homes.Jobs && (entry.store == nil || entry.pin == nil || entry.release == nil || !entry.store.SameAuthority(s.homes.Jobs))) || entry.producer != producer.identity {
		childPublicationOwners.Unlock()
		return empty, false, admissionConflict("child_quiet_request_changed", "The pending quiet result belongs to a different publication owner.")
	}
	raw, expected := append([]byte(nil), entry.command...), entry.identity
	childPublicationOwners.Unlock()
	if !reflect.DeepEqual(obs, observed) {
		return empty, false, admissionConflict("child_quiet_result_changed", "The pending quiet publication belongs to a different child result.")
	}
	var saved canonicalChildPublication
	if err = json.Unmarshal(raw, &saved); err != nil || saved.Action != "child-result-publish" {
		return empty, false, journalError(seam.CodeRouteUnavailable, "child_quiet_identity_unavailable", "The retained quiet publication command is unavailable.")
	}
	cmd := saved.ChildResultPublishCommand
	if a := saved.OriginalAttachment; a != nil {
		cmd.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	actual, err := quietPublicationIdentity(producer.identity, cmd, obs)
	if err != nil || actual != expected || cmd.ResultID != observed.ResultID {
		return empty, false, admissionConflict("child_quiet_request_changed", "The pending quiet publication no longer matches its exact result.")
	}
	if err = producer.validFor(s); err != nil {
		return empty, false, err
	}
	return cmd, true, nil
}
