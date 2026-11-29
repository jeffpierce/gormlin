package diag

import (
	"strings"
	"testing"
)

// A piece that starts inside a quoted string: read from its first byte alone,
// the string's closing quote opens a string and the key after it is missed.
func TestRedactFragmentMasksAKeyAfterACutString(t *testing.T) {
	for name, piece := range map[string]string{
		"inside a string":        `tail of a long string", "cookie":"fixture"}`,
		"first byte was escaped": `"still the string", "cookie":"fixture"}`, // the cut fell between a backslash and this quote
		"between strings":        `, "cookie":"fixture"}`,
		"minified":               `me":"row"},{"id":2,"name":"row"},{"access_token":"fixture"}]}`,
	} {
		if plain, _ := RedactTextPreservingLength(piece); name == "inside a string" && !strings.Contains(plain, "fixture") {
			t.Fatal("the plain reading masks this piece too; the case would prove nothing")
		}
		got := RedactFragmentPreservingLength(piece)
		if len(got) != len(piece) {
			t.Fatalf("%s: length changed from %d to %d", name, len(piece), len(got))
		}
		if strings.Contains(got, "fixture") {
			t.Fatalf("%s: the credential came back: %s", name, got)
		}
	}
}

// A fragment never masks less than the plain reading does.
func TestRedactFragmentMasksAtLeastWhatThePlainReadingMasks(t *testing.T) {
	for _, piece := range []string{
		`{"password":"hunter2","note":"x"}`,
		`Authorization: Bearer abcdefghijklmnop and "quoted" text`,
		`no quotes at all, token=abc123`,
		`"`, `\`, ``, `\"`,
	} {
		plain, _ := RedactTextPreservingLength(piece)
		got := RedactFragmentPreservingLength(piece)
		if len(got) != len(plain) {
			t.Fatalf("%q: lengths differ", piece)
		}
		for i := range plain {
			if plain[i] != piece[i] && got[i] == piece[i] {
				t.Fatalf("%q: byte %d is masked by the plain reading and not by the fragment reading", piece, i)
			}
		}
	}
}
