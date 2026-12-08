package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// movingDOM serves a page and, while it is read, moves the tab to next.
type movingDOM struct {
	fixedSnapshotDOM
	url  *string
	next string
}

func (d movingDOM) ExtractPage(ctx context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	if d.next != "" {
		*d.url = d.next
	}
	return d.fixedSnapshotDOM.ExtractPage(ctx, req)
}

func fileTabURL(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return "file://" + slashed
}

// In Project mode a page read of a tab showing a local file outside the read
// boundary is refused, however the tab got there; a page that moves there
// while it is read is withheld.
func TestProjectPageReadOfAFileTabFollowsTheReadBoundary(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	project, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	for _, dir := range []string{project, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	boundary := tools.NewReadBoundary([]string{project}, nil, tools.CredentialSources{})
	read := func(ctx context.Context, current, next string) (tools.ToolResult, error) {
		url := current
		f := &Family{DOM: movingDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: "PAGE TEXT"}, url: &url, next: next},
			ListTabs: func() TabList { return TabList{ActiveTabID: "t1", Tabs: []TabInfo{{ID: "t1", URL: url, Active: true}}} }}
		raw, _ := json.Marshal(map[string]any{"action": "read_page"})
		return f.Dispatch(ctx, tools.ToolCall{ID: "c", Name: "browser", Arguments: raw})
	}
	project_ := tools.WithReadBoundary(context.Background(), boundary)
	outsideURL := fileTabURL(filepath.Join(outside, "page.html"))

	if _, err := read(project_, outsideURL, ""); err == nil || !strings.Contains(err.Error(), "this tab shows a local file") ||
		!strings.Contains(err.Error(), "is outside them") {
		t.Fatalf("read of a file tab outside: err=%v", err)
	}
	for _, served := range []string{fileTabURL(filepath.Join(project, "page.html")), "https://example.test/"} {
		if result, err := read(project_, served, ""); err != nil || result.IsError || !strings.Contains(string(result.Blocks[0].Data), "PAGE TEXT") {
			t.Fatalf("read of %s: result=%+v err=%v", served, result, err)
		}
	}
	moved, err := read(project_, fileTabURL(filepath.Join(project, "page.html")), outsideURL)
	if err != nil || !moved.IsError || moved.Failure == nil || moved.Failure.Withheld == nil || strings.Contains(moved.Content, "PAGE TEXT") {
		t.Fatalf("a page that moved outside while read was not withheld: %+v err=%v", moved, err)
	}
	// Full and Plan carry no boundary and are untouched.
	if result, err := read(context.Background(), outsideURL, ""); err != nil || result.IsError {
		t.Fatalf("read with no boundary: result=%+v err=%v", result, err)
	}
}
