package fileopen

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func testOpener(t *testing.T) (*Opener, *bytes.Buffer, *[]string) {
	t.Helper()
	var logs bytes.Buffer
	var launched []string
	opener := NewOpener(func() Editor {
		return Editor{Executable: "/usr/bin/editor", Source: "system_default", Revision: 7}
	}, slog.New(slog.NewTextHandler(&logs, nil)))
	opener.launch = func(_ string, _ []string, path string) (int, error) {
		launched = append(launched, path)
		return 42, nil
	}
	return opener, &logs, &launched
}

func writeFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenFileHostRule(t *testing.T) {
	dir := t.TempDir()
	notes := writeFile(t, dir, "notes.txt", "hello")
	plan := writeFile(t, dir, "plan.md", "# Plan\n\nSteps.")
	picture := writeFile(t, dir, "chart.png", "\x89PNG")
	huge := filepath.Join(dir, "huge.md")
	if err := os.WriteFile(huge, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(huge, MaxReadBytes+1); err != nil {
		t.Fatal(err)
	}
	opener, logs, launched := testOpener(t)
	ctx := context.Background()

	reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: notes, Line: 3, Mode: seam.FileOpenEditor})
	if !reply.OK || reply.Name != "notes.txt" || len(*launched) != 1 || (*launched)[0] != notes {
		t.Fatalf("existing file was not launched: %+v %v", reply, *launched)
	}
	receipt := logs.String()
	if !strings.Contains(receipt, "receipt=true") || !strings.Contains(receipt, "file=notes.txt") || !strings.Contains(receipt, "opener=system_default") || strings.Contains(receipt, dir) {
		t.Fatalf("launch receipt must name the file and opener and never the folder: %s", receipt)
	}

	for _, refused := range []struct{ path, message string }{
		{filepath.Join(dir, "gone.txt"), "That file no longer exists: gone.txt"},
		{dir, "That is a folder, not a file: "},
		{"docs/plan.md", "Only a full file path can be opened: plan.md"},
	} {
		for _, mode := range []seam.FileOpenMode{seam.FileOpenEditor, seam.FileOpenDocument, seam.FileOpenBrowser, seam.FileOpenImage} {
			reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: refused.path, Mode: mode})
			if reply.OK || !strings.HasPrefix(reply.Message, refused.message) {
				t.Fatalf("%s in %s mode: got %+v, want refusal %q", refused.path, mode, reply, refused.message)
			}
		}
	}
	if len(*launched) != 1 {
		t.Fatalf("a refused file reached the launcher: %v", *launched)
	}
	if !strings.Contains(logs.String(), "decision=missing") {
		t.Fatalf("refusal cause not logged: %s", logs.String())
	}

	if reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: plan, Mode: seam.FileOpenDocument}); !reply.OK || reply.Text != "# Plan\n\nSteps." || reply.Path != plan {
		t.Fatalf("markdown document text not returned: %+v", reply)
	}
	if reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: huge, Mode: seam.FileOpenDocument}); reply.OK || !reply.TooLarge || reply.Text != "" ||
		reply.Message != "This document is too large to show here. Open it in your editor." {
		t.Fatalf("too-large document not reported: %+v", reply)
	}
	if reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: notes, Mode: seam.FileOpenDocument}); reply.OK || reply.Text != "" {
		t.Fatalf("a text file was read as a Markdown document: %+v", reply)
	}
	if reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: picture, Mode: seam.FileOpenBrowser}); !reply.OK || !strings.HasPrefix(reply.URL, "file:///") || !strings.HasSuffix(reply.URL, "/chart.png") {
		t.Fatalf("image file: URL not returned: %+v", reply)
	}
	if reply := opener.OpenFile(ctx, seam.FileOpenCommand{Path: picture, Mode: seam.FileOpenImage}); !reply.OK || reply.URL != "data:image/png;base64,iVBORw==" {
		t.Fatalf("image bytes not returned as a data URL: %+v", reply)
	}
	if len(*launched) != 1 {
		t.Fatalf("a read launched the editor: %v", *launched)
	}
}
