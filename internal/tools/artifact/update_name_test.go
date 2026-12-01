package artifact

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// An update with no filename must keep the stored name, family and a language
// consistent with that name. Before the fix config.toml became config.txt
// (family text, language still toml) because the content alone sniffs as text/csv.
func TestUpdateWithoutFilenameKeepsNameFamilyAndLanguage(t *testing.T) {
	cases := []struct {
		name, first, second, family, language string
	}{
		{"config.toml", "[server]\nname = \"a, b\"\nport = 8080\n", "[server]\nname = \"c, d\"\nport = 9090\n", "code", "toml"},
		{"build.sh", "#!/bin/sh\necho a, b\nexit 0\n", "#!/bin/sh\necho c, d\nexit 1\n", "code", "bash"},
		{"notes.md", "# Notes\n\nfirst, draft\n", "plain words, then more\nand another, line\n", "markdown", ""},
		{"Dockerfile", "# base\nFROM alpine, 3\nRUN echo a, b\n", "# base\nFROM alpine, 4\nRUN echo c, d\n", "code", "dockerfile"},
		{"Makefile", "# build\nall:\n\techo a, b\n", "# build\nall:\n\techo c, d\n", "code", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, ctx := testStore(t), testContext("")
			created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": tc.name, "content": tc.first}))
			if created.Filename != tc.name || created.Family != tc.family || created.Language != tc.language {
				t.Fatalf("create gave %s/%s/%s, want %s/%s/%s", created.Filename, created.Family, created.Language, tc.name, tc.family, tc.language)
			}
			updated := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": created.ID, "content": tc.second}))
			if updated.Version != 2 || updated.Filename != tc.name || updated.Family != tc.family || updated.Language != tc.language {
				t.Fatalf("update gave v%d %s/%s/%s, want v2 %s/%s/%s", updated.Version, updated.Filename, updated.Family, updated.Language, tc.name, tc.family, tc.language)
			}
		})
	}
}

func decodeReceipt(t *testing.T, result tools.ToolResult) Receipt {
	t.Helper()
	if result.IsError {
		t.Fatal(result.Content)
	}
	var r Receipt
	if err := json.Unmarshal([]byte(result.Content), &r); err != nil {
		t.Fatal(err)
	}
	return r
}
