package gemini

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type decoder struct {
	ctx           context.Context // the dispatch's context, for the media store
	req           seam.DispatchRequest
	sink          seam.StreamSink
	binding       seam.BindingCoordinate
	requestID     string
	sequence      int64
	out           seam.DispatchOutcome
	facts         map[string]int64
	parts         []seam.ContentBlock
	seenCalls     map[string]bool
	lastID        string
	finishReason  string
	serviceTier   string
	tally         streamTally
	onPartRefused func(*protocolError)
}

// streamTally is what the "gemini dispatch ended" line reports about the body.
type streamTally struct {
	chunks, textParts, thoughtParts, signedParts, images int
	parts                                                int
	// thoughtImages are interim reasoning images (decode_media.go): counted,
	// never stored or shown. signedThoughtImages should stay 0 (Google: thought
	// images carry no signature); a non-zero count is worth a look.
	thoughtImages, signedThoughtImages int
	finishReason, serviceTier          string
	facts                              map[string]int64
	partFailure                        *protocolError
}

// protocolError is a response Gormlin could not read. It ends the reply as a
// named failure, unlike a dropped connection, whose result stays uncertain.
type protocolError struct {
	reason         string
	hasPart        bool
	partIndex      int
	hasInlineData  bool
	inlineMIMEType string
	thought        bool
	signatureBytes int
}

func (e *protocolError) Error() string { return "gemini: " + e.reason }

func newDecoder(req seam.DispatchRequest, sink seam.StreamSink, binding seam.BindingCoordinate, requestID string) *decoder {
	return &decoder{req: req, sink: sink, binding: binding, requestID: requestID, facts: map[string]int64{}, seenCalls: map[string]bool{}}
}
