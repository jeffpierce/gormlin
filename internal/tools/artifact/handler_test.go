package artifact

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	return &Store{Root: filepath.Join(root, "records"), Objects: objects.Store{Root: filepath.Join(root, "objects")}}
}
func testContext(root string) context.Context {
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}, StandingAgentID: "agent", OperationID: "operation", ConversationTarget: seam.ConversationCoordinate{ConversationID: "conversation"}})
	if root != "" {
		ctx = workspace.WithRoot(ctx, workspace.Root{Path: root})
	}
	return ctx
}
func call(t *testing.T, s *Store, ctx context.Context, body any) tools.ToolResult {
	t.Helper()
	args, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Handler(s)(ctx, tools.ToolCall{ID: "call", Arguments: args})
	if err != nil {
		return tools.ToolResult{Content: err.Error(), IsError: true}
	}
	return result
}
func TestDetectedFamiliesFromGeneratedFixtures(t *testing.T) {
	zipFixtureFiles := func(files map[string]string) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for name, content := range files {
			f, _ := w.Create(name)
			_, _ = f.Write([]byte(content))
		}
		_ = w.Close()
		return b.Bytes()
	}
	zipFixture := func(ct string) []byte { return zipFixtureFiles(map[string]string{"[Content_Types].xml": ct}) }
	tests := []struct {
		name   string
		data   []byte
		family string
	}{
		{"minimal.png", []byte("\x89PNG\r\n\x1a\n"), "image"}, {"minimal.pdf", []byte("%PDF-1.7\n"), "pdf"},
		{"book.xlsx", zipFixture("<Types><Override PartName=\"/xl/workbook.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet\"/></Types>"), "spreadsheet"},
		{"report.docx", zipFixture("<Types><Override PartName=\"/word/document.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.wordprocessingml.document\"/></Types>"), "document"},
		{"slides.pptx", zipFixture("<Types><Override PartName=\"/ppt/presentation.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.presentationml.presentation\"/></Types>"), "presentation"},
		{"sound.wav", []byte("RIFF\x24\x00\x00\x00WAVEfmt "), "audio"}, {"clip.mp4", []byte("\x00\x00\x00\x18ftypisom"), "video"},
		{"bundle.zip", []byte("PK\x03\x04"), "archive"}, {"rows.csv", []byte("a,b\n1,2\n"), "spreadsheet"},
		{"art.svg", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>"), "svg"}, {"page.html", []byte("<!doctype html><html></html>"), "html"},
		{"readme.md", []byte("# Heading\n"), "markdown"}, {"main.go", []byte("package main\nfunc main() {}"), "code"},
		{"fake.png", []byte("MZ fake executable"), "file"}, {"plain.docx", zipFixtureFiles(map[string]string{"notes.txt": "plain zip"}), "archive"},
		{"chart.docx", zipFixtureFiles(map[string]string{"[Content_Types].xml": "<Types><Default Extension=\"xlsx\" ContentType=\"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet\"/><Override PartName=\"/word/document.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml\"/></Types>"}), "document"},
		{"macro.docm", zipFixture("<Types><Override PartName=\"/word/document.xml\" ContentType=\"application/vnd.ms-word.document.macroEnabled.main+xml\"/></Types>"), "document"},
		{"macro.pptm", zipFixture("<Types><Override PartName=\"/ppt/presentation.xml\" ContentType=\"application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml\"/></Types>"), "presentation"},
		{"macro.xlsm", zipFixture("<Types><Override PartName=\"/xl/workbook.xml\" ContentType=\"application/vnd.ms-excel.sheet.macroEnabled.main+xml\"/></Types>"), "spreadsheet"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := sniff(tc.data, tc.name, "", "", "")
			if got.family != tc.family {
				t.Fatalf("family=%s want %s", got.family, tc.family)
			}
		})
	}
}

func TestLyingExtensionAndFamilyHintAreOverridden(t *testing.T) {
	got, over := sniff([]byte("\x89PNG\r\n\x1a\n"), "fake.txt", "code", "", "")
	if !over || got.family != "image" || got.mediaType != "image/png" {
		t.Fatalf("got %+v overridden=%t", got, over)
	}
}
func TestReceiptIsSmallAndContainsNoContent(t *testing.T) {
	s := testStore(t)
	ctx := testContext("")
	result := call(t, s, ctx, map[string]any{"action": "create", "title": "Hello", "content": "<h1>secret body</h1>"})
	if result.IsError {
		t.Fatal(result.Content)
	}
	var rec Receipt
	if err := json.Unmarshal([]byte(result.Content), &rec); err != nil {
		t.Fatal(err)
	}
	if len(result.Content) >= 2048 || strings.Contains(result.Content, "secret body") || rec.Schema != "gormlin.artifact.receipt.v1" || rec.Version != 1 {
		t.Fatalf("unexpected receipt: %s", result.Content)
	}
	if len(rec.ID) != 32 || len(rec.Digest) != 64 || rec.URI == "" || rec.Family != "html" {
		t.Fatalf("incomplete receipt: %+v", rec)
	}
	got := call(t, s, ctx, map[string]any{"action": "get", "id": rec.ID, "include_content": true})
	var withContent struct {
		Content string  `json:"content"`
		Receipt Receipt `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(got.Content), &withContent); err != nil || withContent.Content != "<h1>secret body</h1>" {
		t.Fatalf("include_content failed: %+v %v", withContent, err)
	}
}
func TestCreatePathListPagingAndBinaryIncludeRefusal(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "picture.png")
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	ctx := testContext(root)
	created := registeredCall(t, root, s, nil, nil, map[string]any{"action": "create", "title": "Picture", "path": path})
	var receipt Receipt
	if err := json.Unmarshal([]byte(created.Content), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Family != "image" || receipt.Filename != "picture.png" {
		t.Fatalf("receipt=%+v", receipt)
	}
	bad := call(t, s, ctx, map[string]any{"action": "get", "id": receipt.ID, "include_content": true})
	if !bad.IsError || !strings.Contains(bad.Content, "ERR-ARTIFACT-BINARY-CONTENT") {
		t.Fatalf("expected typed refusal: %+v", bad)
	}
	call(t, s, ctx, map[string]any{"action": "create", "title": "Second", "content": "# two"})
	page := call(t, s, ctx, map[string]any{"action": "list", "offset": 0, "limit": 1})
	var got struct {
		Artifacts []Receipt `json:"artifacts"`
		Total     int       `json:"total"`
		Next      int       `json:"next_offset"`
	}
	if err := json.Unmarshal([]byte(page.Content), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Artifacts) != 1 || got.Total != 2 || got.Next != 1 || got.Artifacts[0].Title != "Second" {
		t.Fatalf("page=%+v", got)
	}
	second := call(t, s, ctx, map[string]any{"action": "list", "offset": got.Next, "limit": 1})
	var page2 struct {
		Artifacts []Receipt `json:"artifacts"`
		Total     int       `json:"total"`
	}
	if err := json.Unmarshal([]byte(second.Content), &page2); err != nil || len(page2.Artifacts) != 1 || page2.Total != 2 || page2.Artifacts[0].Title != "Picture" {
		t.Fatalf("second page=%+v err=%v", page2, err)
	}
}
func TestRefusedPathAnd128MiBCap(t *testing.T) {
	s := testStore(t)
	missingPath := filepath.Join(t.TempDir(), "absent")
	missing := registeredCall(t, filepath.Dir(missingPath), s, nil, nil, map[string]any{"action": "create", "title": "Missing", "path": missingPath})
	if !missing.IsError || !strings.Contains(missing.Content, "ERR-ARTIFACT-PATH") ||
		!strings.Contains(missing.Content, "file_not_found") || strings.Contains(missing.Content, missingPath) {
		t.Fatalf("missing path cause was not reported safely: %+v", missing)
	}
	large := filepath.Join(t.TempDir(), "large.bin")
	f, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(MaxFile + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	tooBig := registeredCall(t, filepath.Dir(large), s, nil, nil, map[string]any{"action": "create", "title": "Large", "path": large})
	if !tooBig.IsError || !strings.Contains(tooBig.Content, "ERR-ARTIFACT-OVERSIZE") {
		t.Fatalf("oversized path accepted: %+v", tooBig)
	}
}
func TestLegacyV1RecordReadsAsReceiptAndContent(t *testing.T) {
	s := testStore(t)
	id := strings.Repeat("a", 32)
	ref, err := s.Objects.Put(context.Background(), []byte("# old"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	row := map[string]any{"id": id, "versions": []any{map[string]any{"version": 1, "title": "Old", "kind": "markdown", "digest": ref.Digest, "size": ref.Size, "conversation": "conversation", "author_agent": "agent", "operation_id": "old-op"}}}
	encoded, _ := json.Marshal(row)
	if err = os.MkdirAll(s.Root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.path(id), encoded, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := s.Get(context.Background(), id, 1)
	content, readErr := s.ReadContent(context.Background(), doc)
	if err != nil || readErr != nil || content != "# old" || doc.Family != "markdown" {
		t.Fatalf("legacy read %+v %v", doc, err)
	}
	rec := receipt(id, 1, doc.Version)
	if rec.Family != "markdown" || rec.Filename != "artifact.md" {
		t.Fatalf("legacy receipt %+v", rec)
	}
	updated := call(t, s, testContext(""), map[string]any{"action": "update", "id": id, "content": "Plain prose, with commas"})
	var next Receipt
	if updated.IsError || json.Unmarshal([]byte(updated.Content), &next) != nil || next.Family != "markdown" || next.Filename != "artifact.md" {
		t.Fatalf("legacy update lost kind or filename: %s", updated.Content)
	}
}

func TestUpdateKeepsTitleAndRetargetsFilenameWhenContentChangesFamily(t *testing.T) {
	s := testStore(t)
	ctx := testContext("")
	created := call(t, s, ctx, map[string]any{"action": "create", "title": "Plan", "content": "# Heading"})
	var first Receipt
	if err := json.Unmarshal([]byte(created.Content), &first); err != nil {
		t.Fatal(err)
	}
	updated := call(t, s, ctx, map[string]any{"action": "update", "id": first.ID, "content": "<!doctype html><html><body>x</body></html>"})
	var second Receipt
	if err := json.Unmarshal([]byte(updated.Content), &second); err != nil {
		t.Fatal(err)
	}
	if second.Title != "Plan" || second.Filename != "Plan.html" || second.Family != "html" || second.Version != 2 {
		t.Fatalf("updated receipt=%+v", second)
	}
}

func TestDefinitionAdvertisesPathAndValidReceiptActions(t *testing.T) {
	def := Definition()
	if !json.Valid(def.InputSchema) {
		t.Fatalf("invalid artifact schema: %s", def.InputSchema)
	}
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	actions := schema.Properties["action"].Enum
	if strings.Join(actions, ",") != "create,update,get,list" {
		t.Fatalf("actions=%v", actions)
	}
	if !strings.Contains(def.Description, "128 MiB") || !strings.Contains(string(def.InputSchema), "\"path\"") {
		t.Fatalf("file handoff missing from definition: %+v", def)
	}
}
