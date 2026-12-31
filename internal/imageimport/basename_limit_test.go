package imageimport

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSafeBasenameUnicodeLimitPreservesExtension(t *testing.T) {
	for _, name := range []string{strings.Repeat("\u754c", 100) + ".xlsx", strings.Repeat("a", 252) + "\u754c.pdf", strings.Repeat("\u00e9", 200) + ".mov"} {
		got := safeBasename(name)
		if len(got) > 255 || !utf8.ValidString(got) || !strings.HasSuffix(got, name[strings.LastIndex(name, "."):]) {
			t.Fatalf("safeBasename(%q) = %q (%d bytes)", name, got, len(got))
		}
	}
}
