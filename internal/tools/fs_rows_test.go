package tools

import "testing"

func TestFSRowsKeepSavedDirectory(t *testing.T) {
	for _, action := range []string{"list", "search"} {
		for _, key := range []string{"path", "directory"} {
			row := SummarizeToolCall("fs", []byte(`{"action":"`+action+`","`+key+`":"sub","pattern":"needle"}`))
			want := "sub"
			if action == "search" {
				want = `"needle" in sub`
			}
			if row.Target != want {
				t.Errorf("%s %s: got %q, want %q", action, key, row.Target, want)
			}
		}
	}
}
