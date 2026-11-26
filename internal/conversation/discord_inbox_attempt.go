package conversation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type discordInboxAttempt struct {
	mu          sync.Mutex
	identity    []byte
	target      seam.ConversationCoordinate
	attachment  seam.ConversationAttachment
	item        seam.InboxItem
	event       discordEventLine
	reservation *inboxSubmissionAttempt
	eventDone   bool
	eventCause  error
	queueCause  error
	finished    bool
}

func discordAdmissionIdentity(a seam.DiscordInboxAdmission) ([]byte, error) {
	return json.Marshal(struct {
		Principal seam.OpaqueID
		Source    seam.DiscordSourceEvent
		Content   seam.Content
	}{a.Endpoint.PrincipalID, a.Source, a.Content})
}

func discordAttemptDigest(identity []byte, item seam.InboxItem) (string, error) {
	raw, err := json.Marshal(struct {
		Identity json.RawMessage       `json:"identity"`
		Item     seam.InboxItem        `json:"item"`
		Send     *seam.SendCommand     `json:"send"`
		Origin   *seam.AcceptedOrigin  `json:"origin"`
		Endpoint *seam.SurfaceEndpoint `json:"endpoint"`
	}{identity, item, item.Send, discordItemOrigin(item), discordItemEndpoint(item)})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum), nil
}

func discordItemOrigin(item seam.InboxItem) *seam.AcceptedOrigin {
	if item.Send == nil {
		return nil
	}
	return item.Send.Origin
}

func discordItemEndpoint(item seam.InboxItem) *seam.SurfaceEndpoint {
	if item.Send == nil || item.Send.Origin == nil {
		return nil
	}
	return &item.Send.Origin.Endpoint
}

// appendDiscordAttemptFact retries only after exact readback and a successful
// Sync have resolved any earlier uncertain append of this same fact.
func appendDiscordAttemptFact(ctx context.Context, files *TranscriptFiles, conversation seam.OpaqueID, kind string, value any, cause *error) error {
	if *cause != nil {
		confirmed, err := reconcileTranscriptFact(context.WithoutCancel(ctx), string(conversation), kind, value, *cause, files)
		if err != nil {
			return errors.Join(*cause, err)
		}
		*cause = nil
		if confirmed {
			notifyActivityContext(ctx, string(conversation))
			return nil
		}
	}
	err := files.AppendFact(context.WithoutCancel(ctx), string(conversation), kind, value)
	var attempted *TranscriptAppendError
	if errors.As(err, &attempted) {
		*cause = err
	}
	return err
}

func (s *Store) finishDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission, key [2]string, a *discordInboxAttempt) (seam.DiscordInboxReceipt, error) {
	var out seam.DiscordInboxReceipt
	identity, err := discordAdmissionIdentity(admission)
	if err != nil {
		return out, err
	}
	if !bytes.Equal(identity, a.identity) {
		return out, inboxIdentityConflict()
	}
	if !a.mu.TryLock() {
		return out, admissionConflict("discord_admission_pending", "This Discord event is still being admitted. Retry after it finishes.")
	}
	defer a.mu.Unlock()
	if a.finished {
		discordState.mu.Lock()
		source := discordState.sources[key]
		discordState.mu.Unlock()
		return s.readDiscordDuplicate(ctx, admission.Endpoint, source)
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return out, err
	}
	if !a.eventDone {
		if err = appendDiscordAttemptFact(ctx, files, a.item.ConversationID, factDiscordEventAdmitted, a.event, &a.eventCause); err != nil {
			return out, err
		}
		a.eventDone = true
	}
	f := s.flight()
	f.mu.Lock()
	id := a.item.ItemID
	if f.inboxSubmissions[id] != a.reservation || f.inbox[id] != nil || f.rehomeAttempts[id] != nil || f.wakes[id] != nil || f.live[id] != nil {
		f.mu.Unlock()
		return out, inboxIdentityConflict()
	}
	replay := &inboxReplay{Epoch: inboxReplayEpoch, Kind: "discord", Principal: admission.Endpoint.PrincipalID}
	line := replayQueueLine(a.item, replay)
	if err = appendDiscordAttemptFact(ctx, files, a.item.ConversationID, factInboxQueue, line, &a.queueCause); err != nil {
		f.mu.Unlock()
		return out, err
	}
	f.inbox[id] = &inboxRecord{item: a.item, durable: true, replay: replay}
	delete(f.inboxSubmissions, id)
	f.mu.Unlock()
	discordState.mu.Lock()
	source := discordState.sources[key]
	if source.attempt == a {
		source.attempt = nil
		discordState.sources[key] = source
	}
	discordState.mu.Unlock()
	a.finished = true
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(a.item.ConversationID), 0)
	s.log.Info("conversation.discord.inbox_admitted", "module", "conversation", "item_id", id, "conversation_id", a.item.ConversationID,
		"integration_id", admission.Source.IntegrationID, "arrival_sequence", a.item.ArrivalSequence, "event_id", admission.Source.EventID)
	return seam.DiscordInboxReceipt{Conversation: a.target, Attachment: a.attachment, Item: a.item}, nil
}
