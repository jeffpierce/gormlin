package diag

// RedactFragmentPreservingLength is RedactTextPreservingLength for a piece cut
// out of a longer text, when what came before the piece is not known.
//
// The JSON scan pairs quotes from wherever it starts. A piece that starts
// inside a quoted string therefore reads that string's closing quote as an
// opening one, pairs every later quote wrongly, and recognises no key after
// it. So the piece is read each way its first quote can be read: as the start
// of a string (the piece starts between strings), as the end of one (the piece
// starts inside a string), and as the end of one whose first byte is escaped
// by a backslash that was cut off. Whichever reading matches the longer text,
// its masks are among the ones applied, because every reading's masks are
// applied. The other readings can only mask more.
//
// What it cannot do: a single quoted string, or a single credential value,
// longer than the context kept before the piece is not seen whole by any
// reading. Masking that depends on the start of such a value (a JSON document
// carried inside one string, the inside of a very large credential object) is
// lost past that distance.
func RedactFragmentPreservingLength(text string) string {
	first := jsonRedactions(text, false)
	redacted, masked, _ := maskPreservingLength(text, first)
	read := [][]jsonRedaction{first}
	for _, from := range fragmentStarts(text) {
		spans := jsonRedactions(text[from:], false)
		for i := range spans {
			spans[i].start += from
			spans[i].end += from
		}
		if readAlready(read, spans) {
			continue // the same spans give the same masks
		}
		read = append(read, spans)
		_, more, _ := maskPreservingLength(text, spans)
		for i, hit := range more {
			if hit && !masked[i] {
				masked[i] = true
				redacted[i] = '*'
			}
		}
	}
	return string(redacted)
}

// fragmentStarts is where a scan resumes when text starts inside a quoted
// string: just past that string's closing quote, with the first byte of text
// read as itself and read as escaped. A start at 0 is the ordinary reading.
func fragmentStarts(text string) []int {
	var starts []int
	for _, from := range []int{0, 1} {
		if at := closingQuote(text, from); at > 0 && (len(starts) == 0 || starts[0] != at) {
			starts = append(starts, at)
		}
	}
	return starts
}

// closingQuote returns the index just past the first unescaped double quote at
// or after from, walking escapes the way quotedEnd does; 0 when there is none.
func closingQuote(text string, from int) int {
	for i := from; i < len(text); i++ {
		if text[i] == '\\' {
			i++
			continue
		}
		if text[i] == '"' {
			return i + 1
		}
	}
	return 0
}

func readAlready(read [][]jsonRedaction, spans []jsonRedaction) bool {
	for _, seen := range read {
		if len(seen) != len(spans) {
			continue
		}
		same := true
		for i := range seen {
			if seen[i].start != spans[i].start || seen[i].end != spans[i].end {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}
