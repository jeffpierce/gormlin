package artifact

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type denyArtifactRead struct{}

func (denyArtifactRead) Evaluate(req toolperm.Request) toolperm.Verdict {
	if req.Subject() == "fs.read" {
		return toolperm.Verdict{Outcome: toolperm.Deny, Source: "rule", Reason: "fs.read denied by test rule"}
	}
	return toolperm.Verdict{Outcome: toolperm.Allow, Source: "default"}
}
func (denyArtifactRead) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	return toolperm.Decision{}, nil
}

func registeredCall(t *testing.T, root string, s *Store, admitted *tools.AdmittedTools, auth tools.PermissionAuthority, args any) tools.ToolResult {
	t.Helper()
	reg := tools.NewRegistry()
	reg.RegisterRich(Definition(), Handler(s))
	if auth != nil {
		reg.SetPermissions(auth, nil)
	}
	exec := tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		StandingAgentID: "agent", OperationID: "operation", WorkspaceRoot: root,
		ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"}, Admitted: admitted}
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: root})
	ctx = tools.WithExecutionContext(ctx, exec)
	encoded, _ := json.Marshal(args)
	result, err := reg.Run(ctx, tools.ToolCall{ID: "call", Name: "artifact", Arguments: encoded})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPathReadRequiresRoleFsReadAdmission(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	path := filepath.Join(outside, "source.txt")
	if err := os.WriteFile(path, []byte("private file"), 0600); err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	reg := tools.NewRegistry()
	reg.RegisterRich(Definition(), Handler(s))
	admitted, err := tools.ResolveAdmitted("artifact-only", []string{"artifact"}, reg.Definitions())
	if err != nil {
		t.Fatal(err)
	}
	result := registeredCall(t, root, s, admitted, nil, map[string]any{"action": "create", "title": "file", "path": path})
	if !result.IsError || !strings.Contains(result.Content, "ERR-ARTIFACT-PATH") || !strings.Contains(result.Content, "ERR-TOOL-ROLE-DENIED") || !strings.Contains(result.Content, "does not grant fs.read") {
		t.Fatalf("fs.read role denial was not applied: %+v", result)
	}
}

func TestPathReadEvaluatesFsReadPermissionRule(t *testing.T) {
	root := t.TempDir()
	// Inside the project folder, so the project read boundary admits it and
	// the operator's fs.read rule is what refuses it.
	path := filepath.Join(root, "source.txt")
	if err := os.WriteFile(path, []byte("private file"), 0600); err != nil {
		t.Fatal(err)
	}
	result := registeredCall(t, root, testStore(t), nil, denyArtifactRead{}, map[string]any{"action": "create", "title": "file", "path": path})
	if !result.IsError || !strings.Contains(result.Content, "ERR-ARTIFACT-PATH") || !strings.Contains(result.Content, "ERR-TOOL-PERMISSION-DENIED") || !strings.Contains(result.Content, "fs.read denied by test rule") {
		t.Fatalf("fs.read permission denial was not applied: %+v", result)
	}
}

// An artifact made from a file reads that file, so at the Project tier the
// source must be inside the project read boundary.
func TestPathReadFollowsTheProjectReadBoundary(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(outside, []byte("outside file"), 0600); err != nil {
		t.Fatal(err)
	}
	result := registeredCall(t, root, testStore(t), nil, nil, map[string]any{"action": "create", "title": "file", "path": outside})
	if !result.IsError || !strings.Contains(result.Content, "ERR-ARTIFACT-PATH") || !strings.Contains(result.Content, "ERR-TOOL-TIER-DENIED") || !strings.Contains(result.Content, "is outside them") {
		t.Fatalf("artifact source outside the project was not refused: %+v", result)
	}
}

func TestContentMagicPrefixesRemainText(t *testing.T) {
	for _, prefix := range []string{"BMW sales report", "ID3 tag handling notes", "MZ is a prefix", "OggS notes", "fLaC notes", "GIF89a is a format", "%PDF- is a prefix"} {
		got, _ := sniffContent([]byte(prefix), "notes.txt", "", "", "")
		if got.family != "text" || !strings.HasPrefix(got.mediaType, "text/") {
			t.Errorf("%q sniffed as %+v", prefix, got)
		}
	}
}

func TestPathSniffTrimsIncompleteUTF8AtWindowEnd(t *testing.T) {
	name := filepath.Join(t.TempDir(), "unicode.txt")
	data := []byte(strings.Repeat("a", 8191) + "é and more text")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()
	got, _, err := sniffPath(f, info.Size(), name, "", "", "")
	if err != nil || got.family != "text" || got.mediaType != "text/plain" {
		t.Fatalf("sniffed as %+v, err=%v", got, err)
	}
}

func TestPathSniffUsesTextBeforeShortMagicPrefixes(t *testing.T) {
	cases := []struct{ name, body string }{
		{"bmw.bmp", "BMW sales report"}, {"id3.mp3", "ID3 tag"}, {"ogg.ogg", "OggS notes"},
		{"flac.flac", "fLaC notes"}, {"gif.gif", "GIF89a is text"}, {"pdf.pdf", "%PDF- is text"},
		{"rtf.rtf", "{\\rtf is text"}, {"tiny.bin", "a"}, {"four.bin", "hi!!"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, _ := f.Stat()
			got, _, err := sniffPath(f, info.Size(), path, "", "", "")
			if err != nil || got.family != "text" || got.mediaType != "text/plain" {
				t.Fatalf("sniffed as %+v, err=%v", got, err)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "utf16.mp3")
	if err := os.WriteFile(path, []byte{0xff, 0xfe, 'B', 0, 'M', 0, 'W', 0}, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()
	got, _, err := sniffPath(f, info.Size(), path, "", "", "")
	if err != nil || got.family != "text" || got.mediaType != "text/plain" {
		t.Fatalf("UTF-16LE sniffed as %+v, err=%v", got, err)
	}
}

func TestHTMLDocumentWithInlineSVGStaysHTML(t *testing.T) {
	data := []byte(`<!doctype html><html><head></head><body><svg viewBox="0 0 1 1"></svg></body></html>`)
	got, _ := sniffContent(data, "page.html", "", "", "")
	if got.family != "html" || got.extension != ".html" {
		t.Fatalf("inline svg changed document family: %+v", got)
	}
}
