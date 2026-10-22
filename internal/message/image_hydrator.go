package message

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// imageHydrator walks a dispatch request in chronological order: retained
// history first, then the current turn. A planning walk only measures sizes
// and never reads, validates, or mutates. The hydrating walk works on detached
// copies: it validates and reads the objects it sends and replaces omitted
// ones with a placeholder without touching them.
type imageHydrator struct {
	ctx         context.Context
	reader      ImageObjectReader
	delivery    imageDelivery
	model       string // selected model ID, named in a not-accepted placeholder
	basis       string // why images are not sent to the model (outcome.ImageBasis*)
	limit       imageLimit
	planning    bool
	native      bool // one native tool reply, not a whole request
	keepFrom    int  // first replayed (not newest-message) image ordinal that is sent
	current     bool // walking the current turn
	newest      newestMessage
	inNewest    bool // walking the newest user message's content
	pinFrom     int  // first top-level image of that content that belongs to it
	seen        int  // top-level images walked in that content
	ordinal     int
	tally       imageTally
	childImages map[childImageProjectionKey]childImageProjectionCount
}

func (h *imageHydrator) request(req seam.DispatchRequest) (seam.DispatchRequest, error) {
	var err error
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	for i := range req.History.Entries {
		e := &req.History.Entries[i]
		if e.WorkingTurns != nil {
			if e.WorkingTurns, err = h.working(e.WorkingTurns, noNewest); err != nil {
				return req, err
			}
			continue
		}
		if e.Input, err = h.visit(e.Input, 0, false, false); err != nil {
			return req, err
		}
		if e.Response != nil {
			response, err := h.visit(*e.Response, 0, true, false)
			if err != nil {
				return req, err
			}
			e.Response = &response
		}
	}
	h.current = true
	if req.WorkingTurns == nil {
		req.Command.Input, err = h.newestVisit(req.Command.Input, h.newest.turn == currentInput)
		return req, err
	}
	// The current ordinary sequence is canonical host state. Its image blocks
	// are hydrated on a detached copy for the adapter, while the canonical URI
	// references remain journal-stable for later turns.
	req.WorkingTurns, err = h.working(req.WorkingTurns, h.newest.turn)
	return req, err
}

func (h *imageHydrator) working(sequence *seam.WorkingTurnSequence, newest int) (*seam.WorkingTurnSequence, error) {
	if !h.planning {
		sequence = cloneWorkingTurns(sequence)
	}
	for i := range sequence.Turns {
		turn := &sequence.Turns[i]
		var content seam.Content
		var err error
		if i == newest {
			content, err = h.newestVisit(turn.Content, true)
		} else {
			content, err = h.visit(turn.Content, 0, turn.Role == seam.WorkingTurnAssistant, false)
		}
		if err != nil {
			return sequence, err
		}
		if !h.planning {
			turn.Content = content
		}
	}
	return sequence, nil
}

// newestVisit walks user content; when it is the newest message, its trailing
// images are pinned. Subagent images can still become notes to protect the
// request budget without refusing the parent turn.
func (h *imageHydrator) newestVisit(content seam.Content, newest bool) (seam.Content, error) {
	if !newest {
		return h.visit(content, 0, false, false)
	}
	h.inNewest, h.seen, h.pinFrom = true, 0, 0
	if h.newest.images != allImages {
		h.pinFrom = max(topLevelImages(content.Blocks)-h.newest.images, 0)
	}
	defer func() { h.inNewest = false }()
	return h.visit(content, 0, false, false)
}

func (h *imageHydrator) visit(content seam.Content, depth int, assistant, inResult bool) (seam.Content, error) {
	if depth > 16 {
		return content, &imageRefusal{reason: reasonInvalidToolResultNested, err: errors.New("content nesting exceeds image resolution limit")}
	}
	if err := h.ctx.Err(); err != nil {
		return content, err
	}
	if !h.planning {
		content.Blocks = append([]seam.ContentBlock(nil), content.Blocks...)
	}
	for i := range content.Blocks {
		b := &content.Blocks[i]
		// Only a non-media block may nest a result. Deciding this from the
		// original type keeps the planning and hydrating walks in step even
		// when a media block is replaced by text.
		nests := b.ToolResult != nil && !mediaBlockType(b.Type)
		if err := h.block(b, assistant, inResult); err != nil {
			return content, err
		}
		if !nests {
			continue
		}
		result := *b.ToolResult
		var err error
		if result.Content, err = h.visit(result.Content, depth+1, assistant, true); err != nil {
			return content, err
		}
		if !h.planning {
			b.ToolResult = &result
		}
	}
	return content, nil
}

// mediaBlockType names the block types that carry an object payload.
func mediaBlockType(t seam.ContentBlockType) bool {
	return t == seam.ContentBlockImage || t == seam.ContentBlockAudio ||
		t == seam.ContentBlockDocument || t == seam.ContentBlockResource
}

// pinned reports whether a top-level user image belongs to the newest message.
func (h *imageHydrator) pinned(userImage bool) bool {
	if !h.inNewest || !userImage {
		return false
	}
	index := h.seen
	h.seen++
	return index >= h.pinFrom
}

// block prepares one block, replacing it with text when it is omitted or not
// delivered. In a planning walk b points at canonical content and must not be
// written.
func (h *imageHydrator) block(b *seam.ContentBlock, assistant, inResult bool) error {
	image := b.Type == seam.ContentBlockImage
	// An empty result attachment has no media payload to prepare; its
	// reference stays for the adapter's explicit text fallback.
	attachment := inResult && !image && b.Size > 0 && mediaBlockType(b.Type)
	if !image && !attachment {
		return nil
	}
	if b.GeneratedWithoutObject() {
		return nil // a named generation failure carries no object to send
	}
	if handled, err := h.childResultImage(b, inResult); handled {
		return err
	}
	switch {
	case image && !inResult && assistant && b.Generated != nil && !h.delivery.sendsGenerated(*b):
		// Model-produced media the adapter does not send back as media (another
		// route's or account's image, or a route that takes none): the adapter
		// sends its text note, so the object is neither read nor budgeted and
		// never refuses the turn.
		return nil
	case !h.delivery.supported && !inResult:
		return h.notAccepted(b, assistant)
	case !h.delivery.supported || (inResult && !h.delivery.toolResults):
		if !image {
			return nil
		}
		return h.projectNotDelivered(b)
	case !inResult && assistant && b.Generated == nil && !h.delivery.assistant:
		return nil // the adapter leaves assistant images out of its request
	case !image && !strings.HasPrefix(b.URI, objectURIPrefix):
		return nil
	}
	// Planning measures the saved size only. A reference is validated when it
	// is actually sent, so a damaged image that is omitted never blocks.
	size := max(b.Size, 0)
	pinned := h.pinned(image && !inResult && !assistant)
	childImage := !inResult && isSubagentGeneratedImage(b)
	if pinned && !childImage {
		h.tally.pinnedImages++
		h.tally.pinnedBytes += size
	}
	if childImage && !supportedImageMediaType(b.MediaType) {
		if !h.planning {
			h.childImageNote(b, "unsupported_media_type")
		}
		return nil
	}
	if h.planning {
		if !pinned || childImage {
			h.tally.replayed = append(h.tally.replayed, size)
		}
		return nil
	}
	if (!pinned || childImage) && !h.native {
		ordinal := h.ordinal
		h.ordinal++
		if ordinal < h.keepFrom {
			h.tally.omit(size, h.current)
			if childImage {
				h.childImageNote(b, "request_image_budget")
			} else {
				*b = seam.ContentBlock{Type: seam.ContentBlockText, Text: omittedPlaceholder(*b)}
			}
			return nil
		}
	}
	if childImage {
		return h.hydrateChildImage(b, attachment)
	}
	return h.hydrate(b, attachment)
}

// hydrate validates, reads, and encodes one sent object on the detached copy.
func (h *imageHydrator) hydrate(b *seam.ContentBlock, attachment bool) error {
	ref, err := contentObjectRef(*b)
	if err != nil {
		return invalidImageReference(err)
	}
	if h.reader == nil {
		return imageStoreUnavailable()
	}
	if h.tally.sentObjects+1 > h.limit.objects || h.tally.sentBytes+ref.Size > h.limit.bytes {
		if h.native {
			return fmt.Errorf("%w: tool result attachments exceed 32 objects or 32 MiB", errImageRequestBudget)
		}
		return fmt.Errorf("%w: request images exceed the planned image budget", errImageRequestBudget)
	}
	data, err := h.reader.Read(h.ctx, ref)
	if err != nil {
		return imageObjectUnavailable(ref, err)
	}
	// This block exists only in the transient dispatch clone. Canonical
	// accepted content and journal/tool frames retain URI references.
	hydrated := struct {
		Encoding string          `json:"encoding"`
		Data     string          `json:"data"`
		Source   json.RawMessage `json:"source,omitempty"`
	}{Encoding: "base64", Data: base64.StdEncoding.EncodeToString(data)}
	if attachment {
		hydrated.Source = append(json.RawMessage(nil), b.Data...)
	}
	b.Data, err = json.Marshal(hydrated)
	if err == nil {
		h.tally.sentObjects++
		h.tally.sentBytes += int64(len(data))
	}
	return err
}

// projectNotDelivered verifies a tool-result image the route will not send as
// media and replaces it with an explicit text reference. It is never counted
// against the request image budget, because the provider never receives it.
func (h *imageHydrator) projectNotDelivered(b *seam.ContentBlock) error {
	h.tally.notDelivered++
	if h.planning {
		return nil
	}
	ref, err := contentObjectRef(*b)
	if err != nil {
		return invalidImageReference(err)
	}
	if h.reader == nil {
		return imageStoreUnavailable()
	}
	if _, err := h.reader.Read(h.ctx, ref); err != nil {
		return imageObjectUnavailable(ref, err)
	}
	*b = seam.ContentBlock{Type: seam.ContentBlockText, Text: provider.ToolBlockText(*b, nil)}
	return nil
}
