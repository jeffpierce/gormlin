package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNotePageReadReportsChangeAsFact(t *testing.T) {
	var f Family
	ctx := context.Background()
	a := seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c1"}
	b := a
	b.ContextID = "c2"
	if note := f.notePageRead(ctx, "read_page", a, "https://a.test/"); note != "" {
		t.Fatalf("first read has nothing to compare, got %q", note)
	}
	if note := f.notePageRead(ctx, "read_page", a, "https://a.test/"); note != "" {
		t.Fatalf("unchanged page must not be noted, got %q", note)
	}
	note := f.notePageRead(ctx, "read_page", b, "https://b.test/")
	if !strings.Contains(note, "https://a.test/") {
		t.Fatalf("changed page must name the earlier url, got %q", note)
	}
	f.forgetLastRead("navigate")
	if note := f.notePageRead(ctx, "read_page", a, "https://a.test/"); note != "" {
		t.Fatalf("the agent's own navigation is not news, got %q", note)
	}
}
