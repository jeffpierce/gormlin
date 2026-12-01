package artifact

import "testing"

// Follow-ups from the artifacts final review (gormlin_bugs:527).

// G2: an update derives its language afresh from the new name and bytes. The
// old language must not ride along when it no longer fits.
func TestUpdateDoesNotCarryTheOldLanguage(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`
	cases := []struct {
		name, first string
		update      map[string]any
		family      string
		language    string
		filename    string
	}{
		{"config.toml", "[server]\nname = \"a, b\"\nport = 8080\n", map[string]any{"content": svg}, "svg", "", "config.svg"},
		{"Dockerfile", "# base\nFROM alpine, 3\nRUN echo a, b\n", map[string]any{"filename": "Makefile", "content": "# build\nall:\n\techo c, d\n"}, "code", "", "Makefile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, ctx := testStore(t), testContext("")
			created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": tc.name, "content": tc.first}))
			if created.Language == "" {
				t.Fatalf("create gave no language for %s", tc.name)
			}
			args := map[string]any{"action": "update", "id": created.ID}
			for k, v := range tc.update {
				args[k] = v
			}
			u := decodeReceipt(t, call(t, s, ctx, args))
			if u.Family != tc.family || u.Language != tc.language || u.Filename != tc.filename {
				t.Fatalf("update gave %s/%q/%s, want %s/%q/%s", u.Family, u.Language, u.Filename, tc.family, tc.language, tc.filename)
			}
		})
	}
}

// G3: markdown updated with JSON or an XML document retargets like a txt/toml/go
// base does; ordinary markdown, including inline HTML, stays markdown.
func TestMarkdownRetargetsToStructuredContent(t *testing.T) {
	cases := []struct{ content, family, language, filename string }{
		{"{\"a\": [1, 2], \"b\": \"c\"}\n", "code", "json", "notes.json"},
		{"<?xml version=\"1.0\"?>\n<root><a>1</a></root>\n", "code", "xml", "notes.xml"},
		{"# Title\n\n<details><summary>x</summary>y</details>\n", "markdown", "", "notes.md"},
		{"[a link](https://example.com), and prose\nsecond line\n", "markdown", "", "notes.md"},
	}
	for _, tc := range cases {
		s, ctx := testStore(t), testContext("")
		created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": "notes.md", "content": "# Notes\n\nfirst draft\n"}))
		u := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": created.ID, "content": tc.content}))
		if u.Family != tc.family || u.Language != tc.language || u.Filename != tc.filename {
			t.Errorf("update with %.20q gave %s/%q/%s, want %s/%q/%s", tc.content, u.Family, u.Language, u.Filename, tc.family, tc.language, tc.filename)
		}
	}
}

// G4: an explicit .txt name wins over the CSV and markdown guesses.
func TestExplicitTxtNameWinsOverCSVAndMarkdownSniffing(t *testing.T) {
	for _, content := range []string{"Dear sir, thanks.\nBest, me", "- one\n- two, three\n", "# not a heading, really\nbody\n"} {
		s, ctx := testStore(t), testContext("")
		r := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": "notes.txt", "content": content}))
		if r.Filename != "notes.txt" || r.Family != "text" {
			t.Errorf("notes.txt with %.20q became %s (%s)", content, r.Filename, r.Family)
		}
	}
	// No name: the sniffing guess still applies.
	s, ctx := testStore(t), testContext("")
	r := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "title": "Rows", "content": "a,b\n1,2\n"}))
	if r.Family != "spreadsheet" {
		t.Errorf("unnamed csv sniffed as %s", r.Family)
	}
}

// An explicit .md name wins over the JSON/XML retarget, on create and on update,
// the same as an explicit .txt name. Only an update that names nothing retargets.
func TestExplicitMarkdownNameWinsOverStructuredContent(t *testing.T) {
	for _, content := range []string{"{\"a\": [1, 2], \"b\": \"c\"}\n", "<?xml version=\"1.0\"?>\n<root><a>1</a></root>\n"} {
		s, ctx := testStore(t), testContext("")
		c := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": "notes.md", "content": content}))
		if c.Filename != "notes.md" || c.Family != "markdown" {
			t.Errorf("create notes.md with %.12q became %s (%s)", content, c.Filename, c.Family)
		}
		first := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": "notes.md", "content": "# Notes\n\ndraft\n"}))
		u := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": first.ID, "filename": "notes.md", "content": content}))
		if u.Filename != "notes.md" || u.Family != "markdown" {
			t.Errorf("update with explicit notes.md and %.12q became %s (%s)", content, u.Filename, u.Family)
		}
	}
}
