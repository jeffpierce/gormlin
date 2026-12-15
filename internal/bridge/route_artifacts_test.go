package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
	"github.com/jeffpierce/gormlin/internal/artifactsvc"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

type launchCall struct{ action, path string }

type fakeLauncher struct {
	mu    sync.Mutex
	calls []launchCall
}

func (f *fakeLauncher) Open(p string) error   { return f.add("open", p) }
func (f *fakeLauncher) Reveal(p string) error { return f.add("reveal", p) }
func (f *fakeLauncher) add(a, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, launchCall{a, p})
	return nil
}
func (f *fakeLauncher) snapshot() []launchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]launchCall(nil), f.calls...)
}

type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]any
}
type logSink struct {
	mu   sync.Mutex
	recs []logRecord
}

func (s *logSink) Enabled(context.Context, slog.Level) bool { return true }
func (s *logSink) WithAttrs([]slog.Attr) slog.Handler       { return s }
func (s *logSink) WithGroup(string) slog.Handler            { return s }
func (s *logSink) Handle(_ context.Context, r slog.Record) error {
	rec := logRecord{level: r.Level, msg: r.Message, attrs: map[string]any{}}
	r.Attrs(func(a slog.Attr) bool { rec.attrs[a.Key] = a.Value.Any(); return true })
	s.mu.Lock()
	s.recs = append(s.recs, rec)
	s.mu.Unlock()
	return nil
}
func (s *logSink) find(level slog.Level, msg string) []logRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []logRecord
	for _, r := range s.recs {
		if r.level == level && r.msg == msg {
			out = append(out, r)
		}
	}
	return out
}

type artifactHarness struct {
	t        *testing.T
	root     string
	store    *artifact.Store
	launcher *fakeLauncher
	logs     *logSink
	page     *fakePageChannel
	router   *Router
	deps     Deps
	n        int
}

func newArtifactHarness(t *testing.T) *artifactHarness {
	t.Helper()
	root := t.TempDir()
	h := &artifactHarness{t: t, root: root, launcher: &fakeLauncher{}, logs: &logSink{}, page: &fakePageChannel{}}
	h.store = &artifact.Store{Root: filepath.Join(root, "artifact-records"), Objects: objects.Store{Root: filepath.Join(root, "objects")}}
	svc := artifactsvc.New(h.store, filepath.Join(root, "artifact-open"), h.launcher, slog.New(h.logs))
	lanes := NewLanes(nil)
	t.Cleanup(func() { lanes.Close(context.Background()) })
	h.router = &Router{ch: h.page, log: slog.Default()}
	h.deps = Deps{Endpoint: &seam.SurfaceEndpoint{PrincipalID: "operator"}, Lanes: lanes, Artifacts: svc}
	return h
}

func (h *artifactHarness) seed(conversation, family, media, filename, title string, data []byte) artifact.Receipt {
	h.t.Helper()
	h.n++
	id := fmt.Sprintf("%032x", h.n)
	doc, err := h.store.CreateBytes(context.Background(), id, title, family, media, filename, "", data, conversation, "agent-1", fmt.Sprintf("op-%d", h.n))
	if err != nil {
		h.t.Fatalf("seed %s: %v", family, err)
	}
	time.Sleep(3 * time.Millisecond) // distinct created_at for ordering
	return h.store.Receipt(id, doc.Version.Version, doc)
}

// waitPosts waits longer than waitForPosts: the first PDF preview starts the
// PDF engine, which takes seconds under the race detector.
func (h *artifactHarness) waitPosts(n int) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if len(h.page.snapshot()) >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %d posts, got %d", n, len(h.page.snapshot()))
}

var wireKey = regexp.MustCompile(`readonly (\w+)\??:`)

// call sends one envelope through the real router and lane, waits for the
// reply, checks every key it carries against the generated TypeScript wire
// type, and decodes it strictly into the seam type (the wire round trip).
func (h *artifactHarness) call(kind Kind, schema string, req, out any) {
	h.t.Helper()
	n := len(h.page.snapshot())
	h.router.handle(string(kind), rawEnvelope(h.t, schema, fmt.Sprintf("corr-%d", n), req), h.deps)
	h.waitPosts(n + 1)
	raw, err := json.Marshal(h.page.snapshot()[n].payload)
	if err != nil {
		h.t.Fatal(err)
	}
	var env struct {
		Schema  string          `json:"schema_version"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Schema != schema {
		h.t.Fatalf("reply envelope %s: schema=%q err=%v", raw, env.Schema, err)
	}
	h.checkGeneratedKeys(env.Payload)
	dec := json.NewDecoder(bytes.NewReader(env.Payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		h.t.Fatalf("reply does not round-trip into its seam type: %v\n%s", err, env.Payload)
	}
}

func (h *artifactHarness) checkGeneratedKeys(payload []byte) {
	h.t.Helper()
	ts, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "bridge", "generated", "artifacts.gen.ts"))
	if err != nil {
		h.t.Fatal(err)
	}
	known := map[string]bool{}
	for _, m := range wireKey.FindAllStringSubmatch(string(ts), -1) {
		known[m[1]] = true
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				if !known[k] {
					h.t.Errorf("reply key %q is not in the generated artifacts.gen.ts wire types", k)
				}
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	var v any
	json.Unmarshal(payload, &v)
	walk(v)
}

func (h *artifactHarness) list(q seam.ArtifactsListQuery) seam.ArtifactsListReply {
	var r seam.ArtifactsListReply
	h.call(KindQuery, seam.SchemaArtifactsList, q, &r)
	return r
}

func (h *artifactHarness) preview(id string, version int, mode seam.ArtifactPreviewMode, tweak func(*seam.ArtifactsPreviewRequest)) seam.ArtifactsPreviewReply {
	req := seam.ArtifactsPreviewRequest{ID: id, Version: version, Mode: mode}
	if tweak != nil {
		tweak(&req)
	}
	// The first PDF preview of the process may answer "still starting" while
	// the renderer compiles (about 24 s under -race, past the 20 s wait); the
	// desktop asks again, and so does this harness.
	for end := time.Now().Add(pdfsheet.PDFStartupLimit); ; time.Sleep(250 * time.Millisecond) {
		var r seam.ArtifactsPreviewReply
		h.call(KindQuery, seam.SchemaArtifactsPreview, req, &r)
		if r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-PDF-STARTING" || time.Now().After(end) {
			return r
		}
	}
}

func TestArtifactsListReadAndPaging(t *testing.T) {
	h := newArtifactHarness(t)
	a := h.seed("conv-1", "text", "text/plain", "notes.txt", "Meeting notes", []byte("one"))
	b := h.seed("conv-2", "markdown", "text/markdown", "plan.md", "Roadmap", []byte("# two"))
	c := h.seed("conv-1", "code", "text/x-go", "main.go", "Entry point", []byte("package main"))
	if _, err := h.store.UpdateBytes(context.Background(), a.ID, "", "", "", "", "", []byte("one v2"), "conv-1", "agent-1", "op-up"); err != nil {
		t.Fatal(err)
	}

	all := h.list(seam.ArtifactsListQuery{})
	if !all.OK || all.Total != 3 || len(all.Receipts) != 3 || all.Receipts[0].ID != a.ID || all.Receipts[0].Version != 2 {
		t.Fatalf("all: %+v", all)
	}
	if all.Receipts[1].ID != c.ID || all.Receipts[2].ID != b.ID || all.Receipts[0].Schema != "gormlin.artifact.receipt.v1" {
		t.Fatalf("not newest first or wrong schema: %+v", all.Receipts)
	}
	if r := h.list(seam.ArtifactsListQuery{ConversationID: "conv-2"}); r.Total != 1 || r.Receipts[0].ID != b.ID {
		t.Fatalf("conversation filter: %+v", r)
	}
	if r := h.list(seam.ArtifactsListQuery{Family: seam.ArtifactFamilyCode}); r.Total != 1 || r.Receipts[0].ID != c.ID {
		t.Fatalf("family filter: %+v", r)
	}
	if r := h.list(seam.ArtifactsListQuery{Query: "ROAD"}); r.Total != 1 || r.Receipts[0].ID != b.ID {
		t.Fatalf("title query: %+v", r)
	}
	if r := h.list(seam.ArtifactsListQuery{Query: "main.go"}); r.Total != 1 || r.Receipts[0].ID != c.ID {
		t.Fatalf("filename query: %+v", r)
	}
	p1 := h.list(seam.ArtifactsListQuery{Limit: 2})
	if len(p1.Receipts) != 2 || p1.NextCursor == "" || p1.Total != 3 {
		t.Fatalf("page 1: %+v", p1)
	}
	d := h.seed("conv-1", "text", "text/plain", "newer.txt", "Arrived between pages", []byte("new"))
	p2 := h.list(seam.ArtifactsListQuery{Limit: 2, Cursor: p1.NextCursor})
	if len(p2.Receipts) != 1 || p2.Receipts[0].ID != b.ID || p2.NextCursor != "" {
		t.Fatalf("page 2 repeated or skipped a row after a new artifact arrived (%s): %+v", d.ID, p2)
	}
	if r := h.list(seam.ArtifactsListQuery{Cursor: "not-a-cursor"}); r.OK || r.Failure == nil || r.Failure.Code != "ERR-ARTIFACT-CURSOR" {
		t.Fatalf("bad cursor: %+v", r)
	}

	var read seam.ArtifactsReadReply
	h.call(KindQuery, seam.SchemaArtifactsRead, seam.ArtifactsReadQuery{ID: a.ID}, &read)
	if !read.OK || len(read.Receipts) != 2 || read.Receipts[0].Version != 1 || read.Receipts[1].Version != 2 || read.Receipts[0].Digest == read.Receipts[1].Digest {
		t.Fatalf("read versions: %+v", read)
	}
	h.call(KindQuery, seam.SchemaArtifactsRead, seam.ArtifactsReadQuery{ID: strings.Repeat("e", 32)}, &read)
	if read.OK || read.Failure == nil || read.Failure.Code != "ERR-ARTIFACT-NOT-FOUND" {
		t.Fatalf("unknown id: %+v", read)
	}
}

func TestArtifactsMalformedRequestsAreTypedBridgeErrors(t *testing.T) {
	h := newArtifactHarness(t)
	n := len(h.page.snapshot())
	h.router.handle(string(KindQuery), rawEnvelope(t, seam.SchemaArtifactsPreview, "bad-1", map[string]any{"id": "x", "mode": "full", "surprise": 1}), h.deps)
	waitForPosts(t, h.page, n+1)
	raw, _ := json.Marshal(h.page.snapshot()[n].payload)
	if !strings.Contains(string(raw), SchemaBridgeError) {
		t.Fatalf("unknown field must be a bridge error, got %s", raw)
	}
	h.deps.Artifacts = nil
	h.router.handle(string(KindQuery), rawEnvelope(t, seam.SchemaArtifactsList, "unwired", map[string]any{}), h.deps)
	waitForPosts(t, h.page, n+2)
	raw, _ = json.Marshal(h.page.snapshot()[n+1].payload)
	if !strings.Contains(string(raw), SchemaBridgeError) {
		t.Fatalf("unwired service must reply with a typed error, got %s", raw)
	}
}
