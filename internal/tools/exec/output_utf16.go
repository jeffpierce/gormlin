package exec

import (
	"context"
	"log/slog"
	"strings"
	"unicode/utf16"
)

// minUTF16Run is the shortest NUL-interleaved run decoded as UTF-16LE; a
// shorter run, or a stray NUL in ordinary output, is left as it was.
const minUTF16Run = 4

// decodeWindowsText turns UTF-16LE text a Windows tool wrote to its pipe (as
// wsl.exe does, with no BOM: every ASCII character followed by a NUL) into
// UTF-8, so the agent reads the words instead of NUL bytes. Each such run is
// decoded on its own, since one command's output may mix UTF-8 and UTF-16.
func decodeWindowsText(ctx context.Context, channel, text string) string {
	decoded, runs := decodeUTF16Runs(text)
	if runs > 0 {
		slog.InfoContext(ctx, "exec output decoded from UTF-16LE", "module", "tools.exec", "receipt", true,
			"channel", channel, "decision", "utf16le_to_utf8", "runs", runs,
			"cause", "a Windows tool wrote UTF-16LE (NUL-interleaved) text to its output",
			"bytes_in", len(text), "bytes_out", len(decoded))
	}
	return decoded
}

// decodeUTF16Runs returns text with its UTF-16LE runs decoded and how many it
// decoded. A leading UTF-16LE BOM decodes the whole text.
func decodeUTF16Runs(text string) (string, int) {
	if !strings.Contains(text, "\x00") {
		return text, 0
	}
	b := []byte(text)
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		units := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			units = append(units, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return string(utf16.Decode(units)), 1
	}
	var out strings.Builder
	runs := 0
	for i := 0; i < len(b); {
		units := utf16Run(b[i:])
		if len(units) >= minUTF16Run {
			out.WriteString(string(utf16.Decode(units)))
			runs++
			i += 2 * len(units)
			continue
		}
		out.WriteByte(b[i])
		i++
	}
	return out.String(), runs
}

// utf16Run reads the UTF-16LE code units at the start of b: ASCII/Latin-1
// characters (a byte then NUL), plus a unit with a nonzero high byte (a
// character outside Latin-1) when the unit after it is again a byte then NUL.
func utf16Run(b []byte) []uint16 {
	var units []uint16
	for j := 0; j+1 < len(b); j += 2 {
		lo, hi := b[j], b[j+1]
		switch {
		case hi == 0 && lo != 0:
		case hi != 0 && len(units) > 0 && j+3 < len(b) && b[j+3] == 0 && b[j+2] != 0:
		default:
			return units
		}
		units = append(units, uint16(lo)|uint16(hi)<<8)
	}
	return units
}
