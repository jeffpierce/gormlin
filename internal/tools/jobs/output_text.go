package jobs

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pageAlignment says how a model-facing output page was ended, for its receipt.
type pageAlignment struct {
	Decision       string // line, gap, rune, character, lookahead, unchanged
	Cause          string
	TrimmedBytes   int64
	ReadAheadBytes int64 // bytes read past max_bytes to finish a character
}

// alignPageToLine ends a page that has more after it at the last line end (or
// the end of a gap) inside it, so the next page starts on a whole line and no
// line is split between two text_utf8 values. Only bytes are moved to the next
// page; none are dropped: next_cursor moves back by exactly what was trimmed.
// A page that ends the retained output is left as it is, and so is a page
// holding Windows text projections, whose data does not index source bytes.
// A page with no line end or gap at all (one long line) ends on a UTF-8
// character boundary instead, so its text still decodes.
func alignToLineOnce(page *seam.JobOutputPage) pageAlignment {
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

// alignPageToLine ends a page that has more after it on a line end, and so
// that no stream on it ends inside a character: a character split between
// pipe reads, with the other stream's output between the halves, would
// otherwise be unreadable on both pages.
func alignPageToLine(page *seam.JobOutputPage) pageAlignment {
	end := page.NextCursor
	result := alignToLineOnce(page)
	for range len(page.Parts) + 1 {
		if !page.HasMore {
			break
		}
		cut, inside := streamEndsInsideCharacter(page.Parts)
		if !inside || !cutPageAt(page, cut) {
			break
		}
		result = alignToLineOnce(page)
		if result.Decision == "unchanged" {
			result.Decision, result.Cause = "character", "a stream's last bytes on the page were an unfinished character"
		}
		result.TrimmedBytes = end - page.NextCursor
	}
	return result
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

// partText is a part's text view. A character is text in the part where it
// starts: when a pipe read ended inside a character and the rest is in the
// stream's next part, that part's first bytes are already in this text.
type partText struct {
	Text *string
	// IncludesNextPartBytes counts bytes at the end of Text that lie in
	// later parts of the same stream.
	IncludesNextPartBytes int
	// StartsInPreviousPartBytes counts bytes at the start of this part's
	// range that are already in an earlier part's Text.
	StartsInPreviousPartBytes int
}

// streamTexts gives every part its text view, or none when its bytes are not
// UTF-8 text. Parts of one stream are read together, between gaps, because a
// pipe read can end inside a character and the other stream's output can
// land between the two halves. A stream's Text values joined in page order
// are exactly its bytes. Windows text projections are read part by part,
// since their bytes are display text, not the captured bytes.
func streamTexts(parts []seam.JobOutputPart, fragments []string) []partText {
	views := make([]partText, len(parts))
	var runs [][]int
	open := map[seam.JobOutputSource]int{} // source -> index into runs
	for index, part := range parts {
		switch {
		case part.Gap:
			clear(open)
		case len(part.Data) == 0, fragments != nil && fragments[index] != "":
		case part.WindowsTextProjected:
			delete(open, part.Source)
			runs = append(runs, []int{index})
		default:
			at, ok := open[part.Source]
			if !ok {
				at = len(runs)
				open[part.Source] = at
				runs = append(runs, nil)
			}
			runs[at] = append(runs[at], index)
		}
	}
	for _, run := range runs {
		var joined []byte
		var owner []int
		for _, index := range run {
			joined = append(joined, parts[index].Data...)
			for range parts[index].Data {
				owner = append(owner, index)
			}
		}
		binary := map[int]bool{}
		// A part is binary when it holds a byte that is not UTF-8 text, or a
		// character that crosses into a binary part (else its bytes would be
		// both text here and data_base64 there). Repeat until that settles.
		for changed := true; changed; {
			changed = false
			for at := 0; at < len(joined); {
				r, size := utf8.DecodeRune(joined[at:])
				bad := (r == utf8.RuneError && size <= 1) || r == 0
				for k := at; k < at+size; k++ {
					bad = bad || binary[owner[k]]
				}
				if bad {
					for k := at; k < at+size; k++ {
						if !binary[owner[k]] {
							binary[owner[k]], changed = true, true
						}
					}
				}
				at += size
			}
		}
		texts := map[int]*strings.Builder{}
		for _, index := range run {
			if !binary[index] {
				texts[index] = &strings.Builder{}
			}
		}
		for at := 0; at < len(joined); {
			_, size := utf8.DecodeRune(joined[at:])
			if first := owner[at]; !binary[first] {
				texts[first].Write(joined[at : at+size])
				for k := at + 1; k < at+size; k++ {
					if owner[k] != first {
						views[first].IncludesNextPartBytes++
						views[owner[k]].StartsInPreviousPartBytes++
					}
				}
			}
			at += size
		}
		for index, text := range texts {
			value := text.String()
			views[index].Text = &value
		}
	}
	return views
}

// streamEndsInsideCharacter finds, on a page with more after it, the first
// stream whose last bytes on the page are an unfinished character, and the
// source offset where that character starts. The page then ends there so
// the character is read whole on the next page.
func streamEndsInsideCharacter(parts []seam.JobOutputPart) (int64, bool) {
	cut, found := int64(0), false
	tails := map[seam.JobOutputSource][]int{}
	for index, part := range parts {
		switch {
		case part.Gap:
			clear(tails)
		case len(part.Data) == 0:
		case part.WindowsTextProjected:
			delete(tails, part.Source)
		default:
			tails[part.Source] = append(tails[part.Source], index)
		}
	}
	for _, run := range tails {
		var joined []byte
		var offsets []int64
		for _, index := range run {
			joined = append(joined, parts[index].Data...)
			for k := range parts[index].Data {
				offsets = append(offsets, parts[index].Start+int64(k))
			}
		}
		if keep := runeBoundary(joined); keep < len(joined) {
			if at := offsets[keep]; !found || at < cut {
				cut, found = at, true
			}
		}
	}
	return cut, found
}

// cutPageAt ends the page before source offset cut. It reports false, and
// leaves the page alone, when nothing would be left.
func cutPageAt(page *seam.JobOutputPage, cut int64) bool {
	var kept []seam.JobOutputPart
	for _, part := range page.Parts {
		if part.Start >= cut {
			break
		}
		if part.End > cut {
			if !part.Gap {
				part.Data = part.Data[:cut-part.Start]
			}
			part.End = cut
		}
		kept = append(kept, part)
	}
	if len(kept) == 0 {
		return false
	}
	page.Parts, page.NextCursor = kept, cut
	return true
}

// lookaheadBytes bounds how far past max_bytes a page reads to finish a
// character it would otherwise end inside, when trimming back to the
// character's start would leave the page empty (max_bytes can be 1).
const lookaheadBytes = 64

// unfinishedCharacter reports the stream and the source offset of the
// character a page ends inside when line and character alignment cannot end
// the page before it: the page holds nothing else.
func unfinishedCharacter(page seam.JobOutputPage) (seam.JobOutputSource, int64, bool) {
	if !page.HasMore {
		return "", 0, false
	}
	probe := page
	probe.Parts = append([]seam.JobOutputPart(nil), page.Parts...)
	alignPageToLine(&probe)
	cut, inside := streamEndsInsideCharacter(probe.Parts)
	if !inside {
		return "", 0, false
	}
	for _, part := range probe.Parts {
		if !part.Gap && cut >= part.Start && cut < part.End {
			return part.Source, cut, true
		}
	}
	return "", 0, false
}

// characterEnd is the source offset just after the character of source that
// starts at start, read from a longer page; false when a gap or the page's
// end comes first.
func characterEnd(page seam.JobOutputPage, source seam.JobOutputSource, start int64) (int64, bool) {
	var char []byte
	for _, part := range page.Parts {
		if part.End <= start {
			continue
		}
		if part.Gap || part.WindowsTextProjected {
			return 0, false
		}
		if part.Source != source {
			continue
		}
		for at := max(start, part.Start); at < part.End; at++ {
			char = append(char, part.Data[at-part.Start])
			if utf8.FullRune(char) {
				return at + 1, true
			}
		}
	}
	return 0, false
}

// endPageAt ends a page read ahead at the end of the character it finishes.
func endPageAt(page *seam.JobOutputPage, end int64) pageAlignment {
	readEnd := page.NextCursor
	more := page.HasMore || end < readEnd
	if !cutPageAt(page, end) {
		return pageAlignment{Decision: "unchanged", Cause: "read-ahead page was empty"}
	}
	page.HasMore = more
	return pageAlignment{Decision: "lookahead", Cause: "max_bytes ended inside a character; read on to finish it",
		TrimmedBytes: readEnd - end}
}

// Labels for bytes of a character whose other bytes are not on the page.
// A fragment is confirmed only when the stream's own neighbouring bytes
// show it; when they cannot be seen it is only possibly a fragment.
const (
	fragmentStartsInside         = "starts_inside_a_character"
	fragmentPossiblyStartsInside = "possibly_starts_inside_a_character"
	fragmentPossiblyEndsInside   = "possibly_ends_inside_a_character"
	// notAFragment cuts bytes away from the text around them without a
	// label, so they are reported as binary and the rest stays text.
	notAFragment = "binary"
)

// edgeContext is what is known outside the page about each stream's edges.
type edgeContext struct {
	// Before holds, per stream, its last bytes before the page, back to the
	// start of its last character (nil: the stream had none). A stream not
	// in the map has bytes before the page that could not be seen.
	Before map[seam.JobOutputSource][]byte
	// OutputComplete means no byte of any stream follows the page.
	OutputComplete bool
}

// splitEdgeFragments labels the bytes at a stream's edges on this page that
// are not whole characters, and splits them off so the text around them
// stays text. Labels follow source bytes, never the other stream's bytes
// that sit between them. A leading continuation byte is part of a character
// only when the stream's preceding bytes start that character: with nothing
// before it (offset 0, or preceding bytes that start no character) it is
// binary, and when the preceding bytes cannot be seen (a gap, eviction, a
// display-text projection, or too far back) it is only possibly a fragment.
// A trailing unfinished character is possibly a fragment while its rest may
// still come, and binary when the output is complete without it.
func splitEdgeFragments(parts []seam.JobOutputPart, edges edgeContext) ([]seam.JobOutputPart, []string) {
	type run struct {
		indices     []int
		afterBreak  bool // a gap or display-text part precedes it on the page
		endsAtBreak bool // a gap or display-text part follows it on the page
	}
	var runs []*run
	open := map[seam.JobOutputSource]*run{}
	broken := map[seam.JobOutputSource]bool{}
	gapSeen := false
	for index, part := range parts {
		switch {
		case part.Gap:
			for _, r := range open {
				r.endsAtBreak = true
			}
			clear(open)
			gapSeen = true
		case len(part.Data) == 0:
		case part.WindowsTextProjected:
			if r := open[part.Source]; r != nil {
				r.endsAtBreak = true
			}
			delete(open, part.Source)
			broken[part.Source] = true
		default:
			r := open[part.Source]
			if r == nil {
				r = &run{afterBreak: gapSeen || broken[part.Source]}
				open[part.Source] = r
				runs = append(runs, r)
			}
			r.indices = append(r.indices, index)
		}
	}
	label := map[int64]string{} // source offset -> label; offsets are unique across streams
	// A page that starts at offset 0 holds the start of every stream on it:
	// a stream whose first bytes come later still has nothing before them.
	fromStart := len(parts) > 0 && !parts[0].Gap && parts[0].Start == 0
	for _, r := range runs {
		var joined []byte
		var offsets []int64
		source := parts[r.indices[0]].Source
		for _, index := range r.indices {
			joined = append(joined, parts[index].Data...)
			for k := range parts[index].Data {
				offsets = append(offsets, parts[index].Start+int64(k))
			}
		}
		lead := 0
		for lead < len(joined) && !utf8.RuneStart(joined[lead]) {
			lead++
		}
		if lead > 0 {
			before, known := []byte(nil), false
			switch {
			case r.afterBreak:
			case offsets[0] == 0 || fromStart:
				known = true
			default:
				before, known = edges.Before[source]
			}
			confirmed := 0
			if known {
				var finished bool
				confirmed, finished = continuesCharacter(before, joined[:lead])
				// A character that is still unfinished is not one when the
				// stream's next byte starts another, or when the output is
				// complete without its rest: those bytes are binary.
				if !finished && (lead < len(joined) || (!r.endsAtBreak && edges.OutputComplete)) {
					confirmed = 0
				}
			}
			for k := 0; k < lead; k++ {
				switch {
				case known && k < confirmed:
					label[offsets[k]] = fragmentStartsInside
				case !known && k < utf8.UTFMax-1:
					label[offsets[k]] = fragmentPossiblyStartsInside
				default:
					label[offsets[k]] = notAFragment
				}
			}
		}
		if keep := runeBoundary(joined[lead:]) + lead; keep < len(joined) {
			reason := fragmentPossiblyEndsInside
			if !r.endsAtBreak && edges.OutputComplete {
				reason = notAFragment
			}
			for k := keep; k < len(joined); k++ {
				label[offsets[k]] = reason
			}
		}
	}
	if len(label) == 0 {
		return parts, nil
	}
	var out []seam.JobOutputPart
	var reasons []string
	for _, part := range parts {
		if part.Gap || part.WindowsTextProjected || len(part.Data) == 0 {
			out, reasons = append(out, part), append(reasons, "")
			continue
		}
		from := part.Start
		for at := part.Start + 1; at <= part.End; at++ {
			if at != part.End && label[at] == label[at-1] {
				continue
			}
			piece := part
			piece.Start, piece.End = from, at
			piece.Data = part.Data[from-part.Start : at-part.Start]
			reason := label[from]
			if reason == notAFragment {
				reason = ""
			}
			out, reasons = append(out, piece), append(reasons, reason)
			from = at
		}
	}
	return out, reasons
}

// continuesCharacter returns how many of lead's leading continuation bytes
// finish, or validly continue, the character that before's last bytes
// start, and whether they finish it. Zero when before does not end inside a
// character.
func continuesCharacter(before, lead []byte) (int, bool) {
	at := -1
	for i := len(before) - 1; i >= 0 && i >= len(before)-(utf8.UTFMax-1); i-- {
		if utf8.RuneStart(before[i]) {
			at = i
			break
		}
	}
	if at < 0 || utf8.FullRune(before[at:]) {
		return 0, false
	}
	prefix := before[at:]
	for n := 1; n <= len(lead); n++ {
		joined := append(append([]byte(nil), prefix...), lead[:n]...)
		if !utf8.FullRune(joined) {
			continue
		}
		if r, size := utf8.DecodeRune(joined); !(r == utf8.RuneError && size <= 1) && size == len(joined) {
			return n, true
		}
		return 0, false
	}
	// lead ran out while still a valid unfinished character.
	return len(lead), false
}

// lookbehindStart says whether a stream's first bytes on the page are
// continuation bytes whose preceding bytes lie before the page, and where
// the page starts. Only then is a read of the bytes before the page needed.
func lookbehindStart(page seam.JobOutputPage) (int64, bool) {
	if len(page.Parts) == 0 || page.Parts[0].Gap || page.Parts[0].Start == 0 {
		return 0, false
	}
	seen := map[seam.JobOutputSource]bool{}
	for _, part := range page.Parts {
		if part.Gap {
			break
		}
		if len(part.Data) == 0 || seen[part.Source] {
			continue
		}
		seen[part.Source] = true
		if !part.WindowsTextProjected && !utf8.RuneStart(part.Data[0]) {
			return page.Parts[0].Start, true
		}
	}
	return 0, false
}

// precedingBytes takes, from a raw read of the bytes before start, each
// stream's last bytes back to the start of its last character. A stream is
// left out when a gap or display text lies between its last bytes and start,
// or when the read does not reach back to them or to offset 0.
func precedingBytes(behind seam.JobOutputPage, from, start int64, sources []seam.JobOutputSource) map[seam.JobOutputSource][]byte {
	result := map[seam.JobOutputSource][]byte{}
	if behind.NextCursor < start {
		return result // the read stopped short of the page: nothing is known
	}
	for _, source := range sources {
		var tail []byte
		known, done := false, false
		for i := len(behind.Parts) - 1; i >= 0 && !done; i-- {
			part := behind.Parts[i]
			if part.Start >= start {
				continue
			}
			if part.Gap {
				done = true
				break
			}
			if part.Source != source || len(part.Data) == 0 {
				continue
			}
			if part.WindowsTextProjected {
				done = true
				break
			}
			data := part.Data
			if part.End > start {
				data = data[:start-part.Start]
			}
			for k := len(data) - 1; k >= 0; k-- {
				tail = append([]byte{data[k]}, tail...)
				if utf8.RuneStart(data[k]) || len(tail) == utf8.UTFMax-1 {
					known, done = true, true
					break
				}
			}
		}
		if !done && from == 0 {
			known = true
		}
		if known {
			result[source] = tail
		}
	}
	return result
}
