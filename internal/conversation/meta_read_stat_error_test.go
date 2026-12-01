package conversation

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Only an absent transcript is "no transcript". An id that cannot name a file,
// or a stat that fails for another reason, is a real fault: the meta read
// returns that error rather than reporting the chat gone (Sonnet review of
// rosterprobe 53e5f6f7f, Mon 2026-11-30 ~21:00 PT: on that commit a blank id and
// a 300-character id both read as found=false, err=nil).
func TestMetaReadSurfacesPathAndStatErrors(t *testing.T) {
	s, _ := rosterMetaFixture(t, 1)
	files := s.transcriptFiles
	for name, id := range map[string]string{
		"blank id":      "",
		"too-long name": strings.Repeat("a", 300),
	} {
		_, found, err := readMetaFrom(context.Background(), files, id)
		var missing *NotFoundError
		if err == nil || found || errors.As(err, &missing) {
			t.Fatalf("%s: found=%v err=%v, want a real error (not NotFoundError)", name, found, err)
		}
		t.Logf("%s: err=%v", name, err)
	}
}
