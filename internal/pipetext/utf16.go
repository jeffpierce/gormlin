// Package pipetext recognizes Windows UTF-16LE in mixed command pipe output.
package pipetext

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// minUTF16Run is the shortest NUL-interleaved run decoded as UTF-16LE; a
// shorter run, or a stray NUL in ordinary output, is left as it was.
const minUTF16Run = 4

// DecodeUTF16Runs decodes recognized UTF-16LE, leaving ambiguous runs untouched.
func DecodeUTF16Runs(text string) (string, int, int) {
	var out strings.Builder
	pos := 0
	runs, kept := walkUTF16(text, true, func(run decodedRun) {
		out.WriteString(text[pos:run.start])
		out.WriteString(run.text)
		pos = run.end
		if run.bom != 0 {
			// Preserve exec's original BOM behavior for an incomplete tail.
			pos = len(text)
		}
	})
	if runs == 0 {
		return text, runs, kept
	}
	out.WriteString(text[pos:])
	return out.String(), runs, kept
}

// ProjectUTF16 returns the same textual projection and the number of projected
// bytes owned by each original byte. A decoded rune belongs to the first byte
// of its UTF-16 code point (zero bytes are assigned to the following bytes).
// Thus adjacent raw-byte pages reconstruct the projected stream exactly, even
// when they split a code unit. A nil mapping means no transformation.
func ProjectUTF16(text string, streamStart bool) (string, []uint8) {
	var widths []uint8
	var out strings.Builder
	pos := 0
	walkUTF16(text, streamStart, func(run decodedRun) {
		if widths == nil {
			widths = make([]uint8, len(text))
			for i := range widths {
				widths[i] = 1
			}
		}
		out.WriteString(text[pos:run.start])
		out.WriteString(run.text)
		clear(widths[run.start:run.end])
		raw := run.start + run.bom
		for _, ch := range run.text {
			widths[raw] = uint8(utf8.RuneLen(ch))
			raw += 2
			if ch > 0xffff {
				raw += 2
			}
		}
		pos = run.end
	})
	if widths == nil {
		return text, nil
	}
	out.WriteString(text[pos:])
	return out.String(), widths
}

type decodedRun struct {
	start, end, bom int
	text            string
}

func walkUTF16(text string, streamStart bool, emit func(decodedRun)) (runs, kept int) {
	if !strings.Contains(text, "\x00") {
		return 0, 0
	}
	b := []byte(text)
	if streamStart && len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		units := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			units = append(units, uint16(b[i])|uint16(b[i+1])<<8)
		}
		emit(decodedRun{start: 0, end: len(b) &^ 1, bom: 2, text: string(utf16.Decode(units))})
		return 1, 0
	}
	for i := 0; i < len(b); {
		run := utf16Run(b[i:], (i == 0 && streamStart) || (i > 0 && b[i-1] == '\n'))
		if len(run.units) >= minUTF16Run && run.ascii > 0 {
			if !run.ambiguous {
				emit(decodedRun{start: i, end: i + run.bytes, text: string(utf16.Decode(run.units))})
				runs++
			} else {
				// a\0b\0c\0d\0 is "abcd" in UTF-16 and could also be a list.
				kept++
			}
			i += run.bytes
			continue
		}
		i++
	}
	return runs, kept
}

// maxPlainStretch is the most consecutive wide units, all of whose bytes are
// plain ASCII, that a run may hold. Real CJK has such units (名 is 0D 54) but
// rarely many in a row; a file name or a word read at the wrong alignment has
// them all the way along.
const maxPlainStretch = 4

// u16Run is the UTF-16LE code-unit run found at the start of a byte slice.
type u16Run struct {
	units  []uint16
	bytes  int  // bytes the units cover
	ascii  int  // units that are one character then NUL (ASCII or Latin-1)
	spaced bool // an ASCII unit is a space, tab, CR or LF
	wide   bool // a unit above U+00FF (including a surrogate pair)

	// ambiguous: the run is as likely ASCII bytes of a NUL-separated list or
	// binary data as UTF-16 text, so it is kept as bytes (see finish).
	ambiguous bool
}

// utf16Run reads the UTF-16LE code units at the start of b. A unit is a byte
// then NUL (printable ASCII/Latin-1, tab, CR, LF), a surrogate pair, or any
// other BMP unit with a nonzero high byte (Japanese, Chinese, punctuation).
// Wide units are what ASCII text looks like when it is read at the wrong
// alignment, so they are trusted only once the run is anchored: leading ones
// only at the start of the text or of a line, trailing ones only at the end
// of the text. Every stretch of wide units, anywhere in the run, must also
// hold a byte that is not plain ASCII (notPlainASCII) and lie in a text block (textBlock): a stretch of pure
// ASCII bytes is ASCII text at the wrong alignment (UTF-8 beside the run, or
// a NUL-separated list) rather than Chinese or Japanese, and the NULs between
// the ASCII units do not make it text. Control characters, lone surrogates,
// private-use and unassigned units end the run, which keeps binary output
// from being decoded as text.
func utf16Run(b []byte, lineStart bool) u16Run {
	var r u16Run
	lastAnchored, lastAnchoredBytes := 0, 0 // units/bytes through the last ASCII unit
	stretchHigh := false                    // the current stretch of wide units has a byte >= 0x80
	j := 0
	for ; j+1 < len(b); j += 2 {
		lo, hi := b[j], b[j+1]
		u := uint16(lo) | uint16(hi)<<8
		switch {
		case hi == 0:
			if !textByte(lo) {
				goto done
			}
			if len(r.units)-lastAnchored > maxPlainStretch && !stretchHigh {
				// A long stretch of wide units whose bytes are all ASCII is ASCII text
				// read at the wrong alignment (UTF-8 text beside the run, or the names of
				// a NUL-separated list: git ls-files -z, find -print0), not CJK.
				if r.ascii == 0 {
					return u16Run{}
				}
				goto done // j < len(b) here, so the stretch is not taken as a trailing one
			}
			stretchHigh = false
			r.units = append(r.units, u)
			r.ascii++
			r.spaced = r.spaced || lo == ' ' || lo == '\t' || lo == '\r' || lo == '\n'
			lastAnchored, lastAnchoredBytes = len(r.units), j+2
		case u >= 0xD800 && u <= 0xDBFF:
			if j+3 >= len(b) {
				goto done
			}
			low := uint16(b[j+2]) | uint16(b[j+3])<<8
			if low < 0xDC00 || low > 0xDFFF || (r.ascii == 0 && !lineStart) {
				goto done
			}
			r.units = append(r.units, u, low)
			stretchHigh = true
			j += 2
		case u >= 0xDC00 && u <= 0xF8FF, u >= 0xFFFE:
			goto done
		default:
			if !textBlock(u) || (r.ascii == 0 && !lineStart) {
				goto done
			}
			r.units = append(r.units, u)
			stretchHigh = stretchHigh || notPlainASCII(lo) || notPlainASCII(hi)
		}
	}
done:
	if j == len(b) && r.ascii > 0 && stretchHigh {
		return r.finish(len(r.units), j) // trailing wide units run to the end of the text
	}
	return r.finish(lastAnchored, lastAnchoredBytes)
}

// notPlainASCII reports whether a byte cannot belong to ASCII text read at the
// wrong alignment: it is >= 0x80 or a control character other than tab, CR, LF.
// (A zero byte is not evidence: NUL separators land in wide units too.)
func notPlainASCII(c byte) bool {
	return c >= 0x80 || (c > 0 && c < 0x20 && c != '\t' && c != '\r' && c != '\n')
}

// textBlock reports whether a unit above U+00FF lies in a block of assigned
// script, punctuation or symbols that real output uses. Random bytes and ASCII
// read at the wrong alignment land outside these blocks about as often as in.
func textBlock(u uint16) bool {
	switch {
	case u >= 0x0100 && u <= 0x06FF, // Latin extended .. Arabic
		u >= 0x0E00 && u <= 0x0E7F, // Thai
		u >= 0x1E00 && u <= 0x23FF, // Latin extended additional, punctuation, symbols, arrows, math
		u >= 0x2500 && u <= 0x27BF, // box drawing, shapes, dingbats
		u >= 0x3000 && u <= 0x33FF, // CJK punctuation, kana, bopomofo, enclosed CJK
		u >= 0x3400 && u <= 0x4DBF, // CJK extension A
		u >= 0x4E00 && u <= 0x9FFF, // CJK unified ideographs
		u >= 0xAC00 && u <= 0xD7A3, // Hangul syllables
		u >= 0xFF00 && u <= 0xFFEF: // half and full width forms
		return true
	}
	return false
}

// finish cuts the run to units/bytes and judges it. A run needs a space, tab,
// CR or LF unit, else it could be a list of one-char items. A run with wide
// units needs a CR LF unit pair too: UTF-16 output has them at line ends, a
// NUL-separated list never does, and binary data almost never has both them
// and wide units in text blocks. Wide units alone are what ASCII bytes look
// like at the wrong alignment, so they are not evidence of UTF-16.
func (r u16Run) finish(units, bytes int) u16Run {
	r.units, r.bytes = r.units[:units], bytes
	wide, crlf := false, false
	for k, u := range r.units {
		wide = wide || u > 0xFF
		crlf = crlf || (u == '\n' && k > 0 && r.units[k-1] == '\r')
	}
	r.wide = wide
	r.ambiguous = !r.spaced || (wide && !crlf)
	return r
}

// textByte reports whether lo, as the low byte of a unit with a zero high
// byte, is a character: printable, Latin-1 printable, tab, CR or LF.
func textByte(lo byte) bool {
	switch {
	case lo == '\t' || lo == '\r' || lo == '\n':
		return true
	case lo < 0x20 || lo == 0x7F || (lo >= 0x80 && lo < 0xA0):
		return false
	}
	return true
}
