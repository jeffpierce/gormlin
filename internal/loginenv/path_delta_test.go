package loginenv

import (
	"os"
	"strings"
	"testing"
)

func TestPathAddedCountsOnlyNewEntries(t *testing.T) {
	join := func(v ...string) string { return strings.Join(v, string(os.PathListSeparator)) }
	for _, tc := range []struct {
		login, current, want string
		added                int
	}{
		{join("a", "b"), join("a", "b"), join("a", "b"), 0},
		{join("b", "a", "b"), join("a", "b"), join("b", "a"), 0},
		{join("c", "a", "c"), join("a", "b"), join("c", "a", "b"), 1},
	} {
		got, added := mergePath(tc.login, tc.current)
		if got != tc.want || added != tc.added {
			t.Fatalf("got %q/%d want %q/%d", got, added, tc.want, tc.added)
		}
	}
}
