package jobs

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pageAlignment says how a model-facing output page was ended, for its receipt.
type pageAlignment struct {
	Decision     string // line, gap, rune, unchanged
	Cause        string
	TrimmedBytes int64
}

// alignPageToLine ends a page that has more after it at the last line end (or
// the end of a gap) inside it, so the next page starts on a whole line and no
// line is split between two text_utf8 values. Only bytes are moved to the next
// page; none are dropped: next_cursor moves back by exactly what was trimmed.
// A page that ends the retained output is left as it is, and so is a page
// holding Windows text projections, whose data does not index source bytes.
// A page with no line end or gap at all (one long line) ends on a UTF-8
// character boundary instead, so its text still decodes.
func alignPageToLine(page *seam.JobOutputPage) pageAlignment {
	if !page.HasMore || len(page.Parts) == 0 {
		return pageAlignment{Decision: "unchanged", Cause: "last page of retained output"}
	}
	for _, part := range page.Parts {
		if part.WindowsTextProjected {
			return pageAlignment{Decision: "unchanged", Cause: "windows text projection offsets index source bytes"}
		}
		if !part.Gap && int64(len(part.Data)) != part.End-part.Start {
			return pageAlignment{Decision: "unchanged", Cause: "part data does not match its byte range"}
		}
	}
	end := page.NextCursor
	for index := len(page.Parts) - 1; index >= 0; index-- {
		part := page.Parts[index]
		if part.Gap {
			if index == len(page.Parts)-1 {
				return pageAlignment{Decision: "unchanged", Cause: "page already ends at a gap"}
			}
			page.Parts = page.Parts[:index+1]
			page.NextCursor = part.End
			return pageAlignment{Decision: "gap", Cause: "no line end after the last gap", TrimmedBytes: end - part.End}
		}
		if at := bytes.LastIndexByte(part.Data, '\n'); at >= 0 {
			keep := at + 1
			if keep == len(part.Data) && index == len(page.Parts)-1 {
				return pageAlignment{Decision: "unchanged", Cause: "page already ends at a line end"}
			}
			part.Data = part.Data[:keep]
			part.End = part.Start + int64(keep)
			page.Parts = append(page.Parts[:index:index], part)
			page.NextCursor = part.End
			return pageAlignment{Decision: "line", Cause: "page ended inside a line", TrimmedBytes: end - part.End}
		}
	}
	// One line longer than the page: end on a character boundary.
	last := page.Parts[len(page.Parts)-1]
	keep := runeBoundary(last.Data)
	if keep == len(last.Data) || keep == 0 {
		return pageAlignment{Decision: "unchanged", Cause: "line longer than the page; already on a character boundary"}
	}
	last.Data = last.Data[:keep]
	last.End = last.Start + int64(keep)
	page.Parts[len(page.Parts)-1] = last
	page.NextCursor = last.End
	return pageAlignment{Decision: "rune", Cause: "line longer than the page", TrimmedBytes: end - last.End}
}

// runeBoundary returns how much of data ends on a whole UTF-8 character: a
// trailing incomplete sequence (at most 3 bytes) is left for the next page.
func runeBoundary(data []byte) int {
	for back := 1; back <= utf8.UTFMax-1 && back <= len(data); back++ {
		at := len(data) - back
		if !utf8.RuneStart(data[at]) {
			continue
		}
		if r, size := utf8.DecodeRune(data[at:]); r == utf8.RuneError && size <= 1 && !utf8.FullRune(data[at:]) {
			return at
		}
		return len(data)
	}
	return len(data)
}

// textOf is the text view of output bytes: valid UTF-8 without NUL. Anything
// else stays base64 (data_base64), because it is not text a model can read.
func textOf(data []byte) (string, bool) {
	if len(data) == 0 || !utf8.Valid(data) {
		return "", false
	}
	text := string(data)
	if strings.ContainsRune(text, 0) {
		return "", false
	}
	return text, true
}
