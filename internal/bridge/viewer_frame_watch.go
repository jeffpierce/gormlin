package bridge

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// watchFramesRead lets a resumed attachment start streaming. A page that reconnects to the same host keeps its
// transcript and asks only for the frames after its cursor, so it never hydrates and watch() never runs for the
// new attachment. A successful frames read proves the page holds a valid attachment of this viewer's endpoint
// (ReadFrames rejects a stale or foreign one), so when this stream is watching nothing yet, it starts watching
// that attachment from where the read ended. A stream that already watches an attachment keeps it: a background
// tab's poll must not take the stream away from the chat the viewer is looking at.
func (s *viewerFrameStream) watchFramesRead(env Envelope, page seam.ConversationFramePage, log *slog.Logger) {
	var request seam.ConversationFramesRequest
	if err := json.Unmarshal(env.Payload, &request); err != nil || request.AttachmentID == "" || s.deps.Endpoint == nil {
		return
	}
	coord := seam.AttachmentCoordinate{Endpoint: *s.deps.Endpoint, AttachmentID: request.AttachmentID,
		ConversationID: request.ConversationID, AttachmentRevision: request.AttachmentRevision}
	s.mu.Lock()
	if s.ctx.Err() != nil || s.watched.AttachmentID != "" {
		kept := s.watched
		s.mu.Unlock()
		if kept != coord && kept.AttachmentID != "" {
			log.Debug("viewer frames watch kept", "module", "bridge", "receipt", true, "endpoint_id", coord.Endpoint.EndpointID,
				"watching_attachment_id", kept.AttachmentID, "read_attachment_id", coord.AttachmentID,
				"decision", "stream_stays_on_the_hydrated_chat")
		}
		return
	}
	s.watched, s.after, s.resync = coord, page.ThroughSequence, false
	s.wakeLocked()
	s.mu.Unlock()
	log.Info("viewer frames watch registered", "module", "bridge", "receipt", true, "endpoint_id", coord.Endpoint.EndpointID,
		"conversation_id", coord.ConversationID, "attachment_id", coord.AttachmentID, "after_sequence", page.ThroughSequence,
		"cause", "frames_read_on_resumed_attachment")
}
