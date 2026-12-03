package readsnap

import (
	"strings"
	"testing"
)

const b64url = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// A 16-byte signature is 22 base64url characters; the last carries 2 data
// bits and 4 padding bits. Flipping a padding bit changes the cursor text but
// not the bytes a lenient decoder returns, so an edited cursor was accepted
// whenever this happened to be its last character (readpage review a2: the
// 'w' -> 'x' edit, about 1 run in 4). Every such edit must be refused.
func TestEditedCursorPaddingBitsAreRefused(t *testing.T) {
	s, _ := testStore(Options{})
	for i := 0; i < 32; i++ {
		p := put(t, s, "tab1", strings.Repeat("x", 10+i))
		last := p.NextCursor[len(p.NextCursor)-1]
		v := strings.IndexByte(b64url, last)
		if v < 0 {
			t.Fatalf("cursor does not end in base64url: %q", p.NextCursor)
		}
		for bit := 0; bit < 4; bit++ {
			edited := p.NextCursor[:len(p.NextCursor)-1] + string(b64url[v^(1<<bit)])
			_, err := s.Page(PageRequest{Owner: "tab1", Kind: "read_page.text", Cursor: edited})
			refusal(t, err, CodeCursorInvalid, InvalidMalformed)
		}
		if err := next(s, "tab1", p); err != nil {
			t.Fatalf("genuine cursor refused: %v", err)
		}
	}
}
