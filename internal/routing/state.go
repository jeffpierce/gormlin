package routing

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxAttachmentNote bounds the attachment note so a message with many files
// still leaves most of the state for its text.
const maxAttachmentNote = 256

// StateFrom is the decision state of one accepted message: the text of its
// text blocks (host notes left out), then one line naming its attachments by
// kind, count and file name. Attachment content is never sent. A host-driven
// turn (child result, job result, wake) is decided the same way, on its text.
// Text past the bound keeps its start and its end (boundState), so a request
// written after a long paste still reaches the decision model.
func StateFrom(cmd seam.SendCommand) DecisionState {
	var text boundedText
	kinds := map[string][]string{}
	var order []string
	images, attachments := 0, 0
	for _, block := range cmd.Input.Blocks {
		kind := ""
		switch block.Type {
		case seam.ContentBlockText:
			if block.HostPromptMetadata || block.HostGoalControlMetadata {
				continue
			}
			if text.total > 0 {
				text.add("\n")
			}
			text.add(block.Text)
		case seam.ContentBlockImage:
			kind, images = "image", images+1
		case seam.ContentBlockDocument:
			kind = "document"
		case seam.ContentBlockAudio:
			kind = "audio file"
		case seam.ContentBlockResource, seam.ContentBlockResourceLink:
			kind = "resource"
		}
		if kind == "" {
			continue
		}
		attachments++
		if _, seen := kinds[kind]; !seen {
			order = append(order, kind)
		}
		kinds[kind] = append(kinds[kind], block.Filename)
	}
	state := boundState(&text, attachmentNote(order, kinds))
	state.ImageCount, state.AttachmentCount = images, attachments
	state.Continuation = cmd.Origin != nil && cmd.Origin.Work != nil
	return state
}

// StateFromText is the decision state of a DAG task prompt.
func StateFromText(text string) DecisionState {
	var bounded boundedText
	bounded.add(text)
	return boundState(&bounded, "")
}

// attachmentNote is "[Attached: 2 images (a.png, b.png); 1 document]".
func attachmentNote(order []string, kinds map[string][]string) string {
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(order))
	for _, kind := range order {
		names := kinds[kind]
		part := fmt.Sprintf("%d %s", len(names), kind)
		if len(names) != 1 {
			part += "s"
		}
		var named []string
		for _, name := range names {
			if name = strings.TrimSpace(name); name != "" {
				named = append(named, name)
			}
		}
		if len(named) > 0 {
			part += " (" + strings.Join(named, ", ") + ")"
		}
		parts = append(parts, part)
	}
	return "[Attached: " + strings.Join(parts, "; ") + "]"
}

// Cuts a state reports (DecisionState.Cut).
const (
	CutWhole    = "whole"
	CutHeadTail = "head_tail"
)

// headTailMarker joins the start and the end of text cut to fit the state.
const headTailMarker = "\n…\n"

// boundedText collects message text for the state without holding more than
// its first and last StateLimitBytes bytes, and counts its whole length.
type boundedText struct {
	head  strings.Builder
	tail  string
	total int
}

func (b *boundedText) add(s string) {
	if room := StateLimitBytes - b.head.Len(); room > 0 {
		b.head.WriteString(s[:min(room, len(s))])
	}
	if len(s) >= StateLimitBytes {
		b.tail = s[len(s)-StateLimitBytes:]
	} else if b.tail += s; len(b.tail) > StateLimitBytes {
		b.tail = b.tail[len(b.tail)-StateLimitBytes:]
	}
	b.total += len(s)
}

// boundState joins text and note within StateLimitBytes. The note is kept
// (cut to maxAttachmentNote). Text that fits the room left is sent whole;
// longer text is its first half and its last half of that room, joined by
// headTailMarker, each cut on a UTF-8 boundary, so a request at either end
// of a long paste reaches the decision model.
func boundState(text *boundedText, note string) DecisionState {
	capped, cut := false, CutWhole
	if len(note) > maxAttachmentNote {
		note, capped = cutUTF8(note, maxAttachmentNote-1)+"]", true
	}
	room := StateLimitBytes
	if note != "" {
		room -= len(note) + 2
	}
	out := text.head.String()
	if text.total > room {
		room -= len(headTailMarker)
		start := cutUTF8(out, room/2)
		out, capped, cut = start+headTailMarker+suffixUTF8(text.tail, room-len(start)), true, CutHeadTail
	}
	if note != "" {
		if out != "" {
			out += "\n\n"
		}
		out += note
	}
	return DecisionState{Text: out, Bytes: len(out), Capped: capped, Cut: cut}
}

// suffixUTF8 is the longest suffix of s of at most n bytes that starts on a rune boundary.
func suffixUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	start := len(s) - n
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// cutUTF8 is the longest prefix of s of at most n bytes that ends on a rune boundary.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
