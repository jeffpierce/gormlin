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
func StateFrom(cmd seam.SendCommand) DecisionState {
	var text strings.Builder
	kinds := map[string][]string{}
	var order []string
	images, attachments := 0, 0
	for _, block := range cmd.Input.Blocks {
		kind := ""
		switch block.Type {
		case seam.ContentBlockText:
			// Past the bound nothing more can be sent (the state is capped either way).
			if block.HostPromptMetadata || block.HostGoalControlMetadata || text.Len() > StateLimitBytes {
				continue
			}
			if text.Len() > 0 {
				text.WriteString("\n")
			}
			text.WriteString(block.Text)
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
	state := boundState(text.String(), attachmentNote(order, kinds))
	state.ImageCount, state.AttachmentCount = images, attachments
	state.Continuation = cmd.Origin != nil && cmd.Origin.Work != nil
	return state
}

// StateFromText is the decision state of a DAG task prompt.
func StateFromText(text string) DecisionState { return boundState(text, "") }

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

// boundState joins text and note within StateLimitBytes. The note is kept
// (cut to maxAttachmentNote); the text gets the rest, cut at a UTF-8 boundary.
func boundState(text, note string) DecisionState {
	capped := false
	if len(note) > maxAttachmentNote {
		note, capped = cutUTF8(note, maxAttachmentNote-1)+"]", true
	}
	room := StateLimitBytes
	if note != "" {
		room -= len(note) + 2
	}
	if len(text) > room {
		text, capped = cutUTF8(text, room), true
	}
	out := text
	if note != "" {
		if out != "" {
			out += "\n\n"
		}
		out += note
	}
	return DecisionState{Text: out, Bytes: len(out), Capped: capped}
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
