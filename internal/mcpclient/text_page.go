package mcpclient

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

// A server's long text is never cut: it is served a page at a time, the way
// the Palace get serves a memory's content. A page ends on a character
// boundary, never inside a multi-byte character, and says where the next page
// starts. The page bound is the Palace get's max_bytes.
const (
	defaultPageBytes = 65536
	maxPageBytes     = 65536
)

func textSum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// pageText returns the page of text that starts at offset and holds at most
// max bytes (defaultPageBytes when max is 0). sum is textSum(text). Invisible
// characters with a known smuggling use are taken out of the page, as from
// every untrusted result, and counted; the offsets are always the server's.
func pageText(text, sum string, offset, max int) (string, seam.MCPTextRange, error) {
	if max == 0 {
		max = defaultPageBytes
	}
	if max < 1 || max > maxPageBytes {
		return "", seam.MCPTextRange{}, fmt.Errorf("max_bytes must be between 1 and %d", maxPageBytes)
	}
	total := len(text)
	if offset < 0 || offset > total {
		return "", seam.MCPTextRange{}, fmt.Errorf("offset_bytes %d is outside the text, which is %d bytes", offset, total)
	}
	if offset > 0 && offset < total && !utf8.RuneStart(text[offset]) {
		return "", seam.MCPTextRange{}, fmt.Errorf("offset_bytes %d is inside a character; start from a next_offset a page returned", offset)
	}
	end := min(offset+max, total)
	for end > offset && end < total && !utf8.RuneStart(text[end]) {
		end--
	}
	if end == offset && offset < total {
		return "", seam.MCPTextRange{}, fmt.Errorf("max_bytes %d is smaller than the next character", max)
	}
	clean, counts := untrustedcontent.Sanitize(text[offset:end])
	rng := seam.MCPTextRange{OffsetBytes: offset, ReturnedBytes: end - offset, TotalBytes: total, Complete: end == total, SHA256: sum,
		RemovedCharacters: counts.ZeroWidth + counts.Bidi + counts.Tags + counts.Other}
	if end < total {
		next := end
		rng.NextOffset = &next
	}
	return clean, rng, nil
}
