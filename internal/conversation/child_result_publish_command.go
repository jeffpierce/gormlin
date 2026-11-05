package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type canonicalChildPublication struct {
	Action string `json:"action"`
	seam.ChildResultPublishCommand
	OriginalAttachment *canonicalAttachment `json:"original_attachment,omitempty"`
}

func canonicalizeChildPublication(input seam.ChildResultPublishCommand) (seam.ChildResultPublishCommand, error) {
	c := canonicalChildPublication{Action: "child-result-publish", ChildResultPublishCommand: input}
	if a := input.OriginalAttachment; a != nil {
		c.OriginalAttachment = &canonicalAttachment{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > seam.MaxWorkCommandBytes {
		return input, admissionProtocol("child_publication_bounds", "The child publication command exceeds its bound.")
	}
	var frozen canonicalChildPublication
	if json.Unmarshal(raw, &frozen) != nil {
		return input, admissionProtocol("child_publication_encoding", "The child publication command is invalid.")
	}
	cmd := frozen.ChildResultPublishCommand
	if a := frozen.OriginalAttachment; a != nil {
		cmd.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	if !boundedIdentity(string(cmd.ResultID), 512) {
		return cmd, admissionProtocol("child_result_id", "The child result identity is invalid.")
	}
	// Reuse the exact wake coordinate/binding/attachment shape, not its freshness.
	if err := validateWakeShape(seam.WakeCreateCommand{CommandID: cmd.CommandID, ProducerRevision: cmd.ProducerRevision, Source: cmd.Parent, Destination: cmd.Parent, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: cmd.ExpectedConfigRevision, OriginalAttachment: cmd.OriginalAttachment}); err != nil {
		return cmd, err
	}
	return cmd, nil
}

// childResultInput builds the parent inbox payload: final text, outcome, ids and
// error cause, plus the elision counts. The stored observation keeps everything.
func childResultInput(obs seam.ChildResultObservation) (seam.Content, childTranscriptSummary, error) {
	delivered := shapeChildDelivery(obs)
	content, err := encodeChildDelivery(delivered)
	return content, delivered.Transcript, err
}

// encodeChildDelivery is the parent inbox payload of one shaped delivery.
func encodeChildDelivery(delivered deliveredChildResult) (seam.Content, error) {
	raw, err := json.Marshal(struct {
		SchemaVersion string               `json:"schema_version"`
		Observation   deliveredChildResult `json:"observation"`
	}{seam.ChildResultInputSchema, delivered})
	if err != nil || len(raw) > maxJournalPayload {
		return seam.Content{}, admissionProtocol("child_result_input_bounds", "The child result exceeds the parent input bound.")
	}
	return seam.TextContent(string(raw)), nil
}

// legacyChildResultInput is the pre-elision payload (the whole observation). It
// exists only so publications already saved in that shape still validate.
func legacyChildResultInput(obs seam.ChildResultObservation) (seam.Content, error) {
	raw, err := json.Marshal(struct {
		SchemaVersion string                      `json:"schema_version"`
		Observation   seam.ChildResultObservation `json:"observation"`
	}{seam.ChildResultInputSchema, obs})
	if err != nil || len(raw) > maxJournalPayload {
		return seam.Content{}, admissionProtocol("child_result_input_bounds", "The child result exceeds the parent input bound.")
	}
	return seam.TextContent(string(raw)), nil
}
