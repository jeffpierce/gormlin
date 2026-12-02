package artifact

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitFilenameWinsForStructuredText(t *testing.T) {
	cases := []struct{ name, content, family string }{
		{"notes.txt", `{"a": 1}`, "text"},
		{"notes.txt", `<?xml version="1.0"?><root/>`, "text"},
		{"notes.txt", `<!doctype html><html><body>hello</body></html>`, "text"},
		{"notes.txt", `<svg xmlns="http://www.w3.org/2000/svg"/>`, "text"},
		{"data.csv", `{"a": 1}`, "spreadsheet"},
		{"code.go", `{"a": 1}`, "code"},
		{"notes.log", `{"a": 1}`, "text"},
		{"notes.markdown", `{"a": 1}`, "markdown"},
		{"notes.htm", `{"a": 1}`, "html"},
		{"notes.pdf", `{"a": 1}`, "text"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+tc.content, func(t *testing.T) {
			s, ctx := testStore(t), testContext("")
			created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": tc.name, "content": tc.content}))
			if created.Filename != tc.name || created.Family != tc.family {
				t.Errorf("create got %s (%s), want %s (%s)", created.Filename, created.Family, tc.name, tc.family)
			}
			updated := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": created.ID, "filename": tc.name, "content": tc.content}))
			if updated.Filename != tc.name || updated.Family != tc.family {
				t.Errorf("update got %s (%s), want %s (%s)", updated.Filename, updated.Family, tc.name, tc.family)
			}
		})
	}
}

func TestUnnamedUpdateRetargetsStructuredText(t *testing.T) {
	for _, tc := range []struct{ content, filename, family string }{
		{`{"a": 1}`, "notes.json", "code"},
		{`<?xml version="1.0"?><root/>`, "notes.xml", "code"},
		{`<!doctype html><html><body>hello</body></html>`, "notes.html", "html"},
		{`<svg xmlns="http://www.w3.org/2000/svg"/>`, "notes.svg", "svg"},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			s, ctx := testStore(t), testContext("")
			created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": "notes.txt", "content": "plain text"}))
			updated := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": created.ID, "content": tc.content}))
			if updated.Filename != tc.filename || updated.Family != tc.family {
				t.Errorf("got %s (%s), want %s (%s)", updated.Filename, updated.Family, tc.filename, tc.family)
			}
		})
	}
}

func TestExplicitFilenameWinsForTextPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source.json")
	if err := os.WriteFile(path, []byte(`{"a": 1}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	created := decodeReceipt(t, registeredCall(t, root, s, nil, nil, map[string]any{"action": "create", "filename": "notes.txt", "path": path}))
	if created.Filename != "notes.txt" || created.Family != "text" {
		t.Errorf("create got %s (%s), want notes.txt (text)", created.Filename, created.Family)
	}
	updated := decodeReceipt(t, registeredCall(t, root, s, nil, nil, map[string]any{"action": "update", "id": created.ID, "filename": "notes.txt", "path": path}))
	if updated.Filename != "notes.txt" || updated.Family != "text" {
		t.Errorf("update got %s (%s), want notes.txt (text)", updated.Filename, updated.Family)
	}
}

func TestExplicitFilenamePreservesLanguageHint(t *testing.T) {
	for _, tc := range []struct{ name, language, content string }{
		{"script.txt", "python", "print('hello')\n"},
		{"build.gradle", "groovy", "println 'hello'\n"},
		{"program.go", "go", "package main\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ctx := testStore(t), testContext("")
			created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": tc.name, "language": tc.language, "content": tc.content}))
			if created.Filename != tc.name || created.Family != "code" || created.Language != tc.language {
				t.Errorf("create got %s/%s/%q, want %s/code/%q", created.Filename, created.Family, created.Language, tc.name, tc.language)
			}
			updated := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": created.ID, "filename": tc.name, "language": tc.language, "content": tc.content}))
			if updated.Filename != tc.name || updated.Family != "code" || updated.Language != tc.language {
				t.Errorf("update got %s/%s/%q, want %s/code/%q", updated.Filename, updated.Family, updated.Language, tc.name, tc.language)
			}
		})
	}
}

func TestExplicitFilenamePreservesCodeFamilyHint(t *testing.T) {
	s, ctx := testStore(t), testContext("")
	const name = "script.txt"
	created := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "create", "filename": name, "family": "code", "content": "print('hello')\n"}))
	if created.Filename != name || created.Family != "code" || created.Language != "" {
		t.Errorf("create got %s/%s/%q, want %s/code with no language", created.Filename, created.Family, created.Language, name)
	}
	updated := decodeReceipt(t, call(t, s, ctx, map[string]any{"action": "update", "id": created.ID, "filename": name, "family": "code", "content": "print('again')\n"}))
	if updated.Filename != name || updated.Family != "code" || updated.Language != "" {
		t.Errorf("update got %s/%s/%q, want %s/code with no language", updated.Filename, updated.Family, updated.Language, name)
	}
}
