package jobs

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type outputPart struct {
	seam.JobOutputPart
	WindowsTextProjected bool    `json:"windows_text_projected,omitempty"`
	TextUTF8             *string `json:"text_utf8,omitempty"`
	// A character split between two parts of one stream is text in the part
	// where it starts; these count the bytes that crossed.
	TextIncludesNextPartBytes     int `json:"text_includes_next_part_bytes,omitempty"`
	TextStartsInPreviousPartBytes int `json:"text_starts_in_previous_part_bytes,omitempty"`
	// UTF8Fragment marks bytes of a character whose other bytes are not on
	// this page (data_base64): a fragment of text, not binary data.
	UTF8Fragment string `json:"utf8_fragment,omitempty"`
}

type outputReply struct {
	seam.JobOutputPage
	Parts                    []outputPart  `json:"parts"`
	TextParts                int           `json:"-"`
	BinaryParts              int           `json:"-"`
	FragmentParts            int           `json:"-"`
	Alignment                pageAlignment `json:"-"`
	RedactedCredentialValues int           `json:"redacted_credential_values,omitempty"`
	RedactionNotice          string        `json:"redaction_notice,omitempty"`
}

func redactOutputPage(page seam.JobOutputPage) (outputReply, int) {
	return redactOutputPageEndingAt(page, nil, nil)
}

// redactOutputPageEndingAt masks a page and ends it at endAt, when the page
// was read ahead to finish a character, or on a line end otherwise. before
// is each stream's bytes just before the page, where they were read.
func redactOutputPageEndingAt(page seam.JobOutputPage, endAt *int64, before map[seam.JobOutputSource][]byte) (outputReply, int) {
	page.Parts = append([]seam.JobOutputPart(nil), page.Parts...)
	redacted := 0
	streams := make(map[seam.JobOutputSource]*outputStream)
	flush := func() {
		for source, stream := range streams {
			content := stream.data.String()
			safe, count := diag.RedactTextPreservingLength(content)
			redacted += count
			if count > 0 {
				projected := []byte(safe)
				offset := 0
				for item, partIndex := range stream.partIndexes {
					length := stream.partLengths[item]
					page.Parts[partIndex].Data = append([]byte(nil), projected[offset:offset+length]...)
					offset += length
				}
			}
			delete(streams, source)
		}
	}
	for index := range page.Parts {
		part := &page.Parts[index]
		if part.Gap {
			flush()
			continue
		}
		if len(part.Data) == 0 {
			continue
		}
		stream := streams[part.Source]
		if stream == nil {
			stream = &outputStream{}
			streams[part.Source] = stream
		}
		stream.data.Write(part.Data)
		stream.partIndexes = append(stream.partIndexes, index)
		stream.partLengths = append(stream.partLengths, len(part.Data))
	}
	flush()
	// Masked first, with the whole page as context; then the page is ended on
	// a line so the next one starts on a whole line.
	var alignment pageAlignment
	if endAt != nil {
		alignment = endPageAt(&page, *endAt)
	} else {
		alignment = alignPageToLine(&page)
	}
	var fragments []string
	coverage := page.Coverage
	page.Parts, fragments = splitEdgeFragments(page.Parts, edgeContext{Before: before,
		OutputComplete: !page.HasMore && coverage.Closed && coverage.DrainComplete && !coverage.UnobservedTail})
	reply := outputReply{JobOutputPage: page, Parts: make([]outputPart, 0, len(page.Parts)), Alignment: alignment}
	texts := streamTexts(page.Parts, fragments)
	for index, part := range page.Parts {
		view := outputPart{JobOutputPart: part, WindowsTextProjected: part.WindowsTextProjected}
		if fragments != nil && fragments[index] != "" {
			view.UTF8Fragment = fragments[index]
			reply.FragmentParts++
		} else if text := texts[index]; text.Text != nil {
			// Text travels once, readable; data_base64 is only for bytes
			// that are not UTF-8 text. Offsets still index source bytes.
			view.TextUTF8 = text.Text
			view.TextIncludesNextPartBytes = text.IncludesNextPartBytes
			view.TextStartsInPreviousPartBytes = text.StartsInPreviousPartBytes
			view.Data = nil
			reply.TextParts++
		} else if len(part.Data) > 0 {
			reply.BinaryParts++
		}
		reply.Parts = append(reply.Parts, view)
	}
	if redacted > 0 {
		reply.RedactedCredentialValues = redacted
		reply.RedactionNotice = fmt.Sprintf(
			"Gormlin redacted %d credential-shaped value(s) from this output page. Output byte offsets and the next cursor still refer to the original observed bytes.", redacted)
	}
	if page.RedactedBytes > 0 {
		reply.RedactionNotice = fmt.Sprintf("Gormlin masked %d bytes in this page using retained source context. Byte offsets and cursors still refer to original output.", page.RedactedBytes)
	}
	if page.RedactionContextIncomplete {
		reply.RedactionNotice += " Redaction context is incomplete because output has gaps or an open/unknown tail; this is not a claim that all credentials can be recognized."
	}
	return reply, redacted
}

type outputStream struct {
	data        strings.Builder
	partIndexes []int
	partLengths []int
}
