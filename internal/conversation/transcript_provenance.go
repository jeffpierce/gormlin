package conversation

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type storedWorkOrigin struct {
	id, kind, producerKind, resource, principal, standing, conversation string
}

type storedAdmissionOrigin struct {
	Origin   *seam.AcceptedOrigin `json:"origin"`
	Endpoint seam.SurfaceEndpoint `json:"endpoint"`
}

func unknownTranscriptSource() *seam.TranscriptProvenance {
	return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceUnknown}
}

func sqlIn(values []string) (string, []any) {
	marks := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		marks[i], args[i] = "?", value
	}
	return strings.Join(marks, ","), args
}

// attachTranscriptProvenanceTx joins only the message page already selected by
// the transcript read to its accepted operation and immutable origin. Invalid,
// legacy, or ambiguous evidence remains unknown.
func attachTranscriptProvenanceTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	type record struct {
		generation int64
		raw        string
	}
	messageIDs := make([]string, 0, len(messages))
	seenMessages := make(map[string]struct{})
	for _, message := range messages {
		if message.Role == "assistant" && message.MessageID != "" {
			if _, ok := seenMessages[message.MessageID]; !ok {
				messageIDs = append(messageIDs, message.MessageID)
				seenMessages[message.MessageID] = struct{}{}
			}
		}
	}
	records := make(map[int64][]record)
	workIDSet := make(map[string]struct{})
	if len(messageIDs) > 0 {
		in, args := sqlIn(messageIDs)
		queryArgs := append([]any{conversationID, conversationID}, args...)
		rows, err := tx.Query(ctx, `SELECT m.generation,COALESCE(d.origin_json,'') FROM operations o JOIN messages m ON m.message_id=o.message_id AND m.role='assistant' LEFT JOIN dispatch_intents d ON d.operation_id=o.operation_id WHERE o.conversation_id=? AND m.conversation_id=? AND m.message_id IN (`+in+`)`, queryArgs...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var generation int64
			var raw string
			if err := rows.Scan(&generation, &raw); err != nil {
				_ = rows.Close()
				return err
			}
			records[generation] = append(records[generation], record{generation, raw})
			var saved storedAdmissionOrigin
			if json.Unmarshal([]byte(raw), &saved) == nil && saved.Origin != nil && saved.Origin.Kind == "work" && saved.Origin.Work != nil && saved.Origin.Work.WorkOriginID != "" {
				workIDSet[string(saved.Origin.Work.WorkOriginID)] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	works := make(map[string]storedWorkOrigin, len(workIDSet))
	if len(workIDSet) > 0 {
		workIDs := make([]string, 0, len(workIDSet))
		for id := range workIDSet {
			workIDs = append(workIDs, id)
		}
		in, args := sqlIn(workIDs)
		rows, err := tx.Query(ctx, `SELECT work_origin_id,origin_kind,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id FROM work_origins WHERE work_origin_id IN (`+in+`)`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var w storedWorkOrigin
			if err := rows.Scan(&w.id, &w.kind, &w.producerKind, &w.resource, &w.principal, &w.standing, &w.conversation); err != nil {
				_ = rows.Close()
				return err
			}
			works[w.id] = w
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	byGeneration := make(map[int64]*seam.TranscriptProvenance, len(records))
	for generation, items := range records {
		if len(items) == 1 {
			byGeneration[generation] = decodeTranscriptProvenance(items[0].raw, conversationID, works)
		} else {
			byGeneration[generation] = unknownTranscriptSource()
		}
	}
	for i := range messages {
		if messages[i].Role == "user" {
			messages[i].Provenance = byGeneration[messages[i].Generation]
			if messages[i].Provenance == nil {
				messages[i].Provenance = unknownTranscriptSource()
			}
		}
	}
	return nil
}

func decodeTranscriptProvenance(raw, conversationID string, works map[string]storedWorkOrigin) *seam.TranscriptProvenance {
	if raw == "" {
		return unknownTranscriptSource()
	}
	var saved storedAdmissionOrigin
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Origin == nil {
		return unknownTranscriptSource()
	}
	origin := saved.Origin
	// AcceptedOrigin.Endpoint is deliberately private on the normal wire
	// shape. Durable journal admission stores it beside origin in this wrapper;
	// restore that source-of-truth endpoint before validating historic GUI
	// provenance after restart.
	origin.Endpoint = saved.Endpoint
	if origin.InboxOperator != nil && !*origin.InboxOperator {
		p := unknownTranscriptSource()
		p.PrincipalID = origin.Endpoint.PrincipalID
		return p
	}
	if origin.Kind == "local-gui" && origin.Endpoint.EndpointID != "" && origin.Endpoint.Generation > 0 && origin.Endpoint.HostID != "" && origin.Endpoint.PrincipalID != "" && origin.ConversationID == seam.OpaqueID(conversationID) {
		return &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman, PrincipalID: origin.Endpoint.PrincipalID}
	}
	if origin.Kind != "work" || origin.Work == nil {
		return unknownTranscriptSource()
	}
	p := origin.Work.Producer
	w, ok := works[string(origin.Work.WorkOriginID)]
	if !ok || w.id != string(origin.Work.WorkOriginID) || w.kind == "" || w.producerKind != p.Kind || w.resource != string(p.ResourceID) || w.principal != string(p.PrincipalID) || w.standing != string(p.StandingAgentID) || w.conversation != string(p.ConversationID) {
		return unknownTranscriptSource()
	}
	kind := seam.TranscriptSourceAutomated
	if p.Kind == "heartbeat.occurrence" {
		kind = seam.TranscriptSourceHeartbeat
	}
	return &seam.TranscriptProvenance{Kind: kind, ProducerKind: p.Kind, ProducerResourceID: p.ResourceID, WorkOriginID: origin.Work.WorkOriginID, StandingAgentID: p.StandingAgentID, ConversationID: p.ConversationID}
}
